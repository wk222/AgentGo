package governance

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentgo/internal/coderuntime"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
)

// ToolInvokeFunc executes a tool with JSON arguments (registry / ToolsNode backend).
type ToolInvokeFunc func(ctx context.Context, argumentsJSON string) (string, error)

// InvokeWithPolicy runs the ADK governance pipeline (validators, budget, approval, StatefulInterrupt).
// Used by ADK WrapInvokableToolCall and Compose ToolMiddleware.
func (m *GovernanceMiddleware) InvokeWithPolicy(ctx context.Context, toolName, argumentsInJSON string, endpoint ToolInvokeFunc) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if endpoint == nil {
		return "", fmt.Errorf("governance: nil endpoint")
	}
	if m == nil {
		if endpoint == nil {
			return "", fmt.Errorf("governance: nil endpoint")
		}
		return endpoint(ctx, argumentsInJSON)
	}
	wasInterrupted, hasState, st := tool.GetInterruptState[ToolApprovalPause](ctx)
	if noPrompt(ctx) {
		// A call made from inside a script run: the interrupt state in ctx belongs to the script's own approval,
		// not to this call, so it must not be mistaken for a resume of it.
		wasInterrupted, hasState = false, false
	}
	ctx = withToolDefinition(ctx, m.policy.registry(), toolName)
	if wasInterrupted && hasState {
		if st.DefinitionID != ToolDefinitionFromContext(ctx) {
			return "", fmt.Errorf("governance: tool definition changed; request fresh approval")
		}
		// A paused approval belongs to the project it was raised in. Restore that
		// scope before looking the request up: the approval row is bound to its
		// workspace, and the resumed run may be assembled under another active one.
		if st.Workspace != "" {
			ctx = WithWorkspaceRoot(ctx, st.Workspace)
		}
		ctx = restoreExecution(ctx, st.ExecutionID)
		if st.CheckpointID != "" {
			ctx = coderuntime.WithCheckpointID(ctx, st.CheckpointID)
		}
	}

	if m.policy.BlockedTools[toolName] {
		m.recordAudit(ctx, "policy_deny", toolName, argumentsInJSON, "denied", "CRITICAL", "Tool strictly blocked by static policy")
		return "", refuse([]Hint{HintStopRetrying, HintAskUser},
			"governance: tool %s is strictly blocked by policy", toolName)
	}

	isDynamic := isLikelyDynamicTool(toolName, m.policy)
	pipeCtx := PipelineContext(ctx, m.policyForCall(ctx), toolName, argumentsInJSON, isDynamic)
	if m.queue != nil {
		n, err := m.queue.recentCalls(ctx, executionID(ctx, m.workspaceRoot(ctx)), toolName)
		if err != nil {
			return "", fmt.Errorf("governance: read execution counters: %w", err)
		}
		pipeCtx.RecentCalls = n
		same, err := m.queue.repeatedIdenticalCalls(ctx, executionID(ctx, m.workspaceRoot(ctx)), CallSignature(toolName, argumentsInJSON))
		if err != nil {
			return "", fmt.Errorf("governance: read execution counters: %w", err)
		}
		pipeCtx.IdenticalCalls = same
	}
	var pipeDecision ToolControlDecision
	if m.pipeline != nil {
		pipeDecision = m.pipeline.Evaluate(pipeCtx)
	} else {
		pipeDecision = m.policy.Control.evaluateToolCall(m.policy.registry(), toolName, isDynamic)
	}
	if !pipeDecision.Allowed {
		reason := pipeDecision.Reason
		if reason == "" {
			reason = "policy pipeline denied"
		}
		m.recordAudit(ctx, "policy_deny", toolName, argumentsInJSON, "denied", string(pipeDecision.Risk), reason)
		// The hint follows the reason: a traversal refusal means "fix the path",
		// while a rate limit means "do less", and telling the model the wrong one
		// sends it into another refusal.
		return "", WithHints(fmt.Errorf("governance: %s", reason), hintsForDecision(pipeDecision)...)
	}

	risk := m.policy.EffectiveRisk(toolName, pipeDecision)

	if err := m.validators.Validate(ctx, toolName, argumentsInJSON, risk); err != nil {
		m.recordAudit(ctx, "validator_deny", toolName, argumentsInJSON, "denied", string(risk), err.Error())
		return "", err
	}

	payloadHash := ComputePayloadHash(toolName, argumentsInJSON)

	if risk == RiskLow && !pipeDecision.RequiresApproval {
		out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, "", payloadHash, false)
		resStr := "success"
		if err != nil {
			resStr = "error: " + err.Error()
		}
		m.recordAudit(ctx, "tool_invoke", toolName, argumentsInJSON, resStr, string(risk), "Executed bypass (low risk, no approval required)", out)
		return out, err
	}

	needsApproval, approvalRule := m.policy.ApprovalReasonFor(ctx, toolName, pipeDecision)
	if !needsApproval {
		out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, "", payloadHash, len(pipeDecision.GrantDirs) > 0)
		resStr := "success"
		if err != nil {
			resStr = "error: " + err.Error()
		}
		m.recordAudit(ctx, "tool_invoke", toolName, argumentsInJSON, resStr, string(risk), "Executed bypass (policy does not require approval)", out)
		return out, err
	}

	aid, hasAid := approvalAidOf(toolName)
	if hasAid && aid.Waive != nil && !wasInterrupted {
		if waive, why := aid.Waive(ctx, argumentsInJSON); waive {
			out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, "", payloadHash, false)
			resStr := "success"
			if err != nil {
				resStr = "error: " + err.Error()
			}
			m.recordAudit(ctx, "approval_waived", toolName, argumentsInJSON, resStr, string(risk), "Executed without asking: "+why, out)
			return out, err
		}
	}

	if m.queue == nil {
		return "", fmt.Errorf("governance: approval queue unavailable")
	}
	// The user already said "allow this" for the rest of the conversation.
	// CRITICAL calls, calls that open folders outside the workspace and calls that
	// need a private-network host allowed always ask again. A hand-off to a child agent of this runtime
	// is classed CRITICAL but can be remembered: the child's own calls still go through this policy.
	if !wasInterrupted && (risk != RiskCritical || isChildRunTool(toolName)) && len(pipeDecision.GrantDirs) == 0 && len(pipeDecision.GrantHosts) == 0 &&
		m.policy.grants().IsRemembered(SessionIDFromContext(ctx), toolName, argumentsInJSON) {
		out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, "", payloadHash, false)
		resStr := "success"
		if err != nil {
			resStr = "error: " + err.Error()
		}
		m.recordAudit(ctx, "approval_remembered", toolName, argumentsInJSON, resStr, string(risk), "Executed under an earlier approval remembered for this session", out)
		return out, err
	}
	// A saved "this kind of command" rule. Unlike the session memory above it also covers CRITICAL shell calls,
	// because the rule only ever matches plain commands of a short list of ordinary programs (see pattern_rules.go).
	if !wasInterrupted && len(pipeDecision.GrantDirs) == 0 && len(pipeDecision.GrantHosts) == 0 &&
		m.policy.grants().MatchesPatternRule(toolName, m.workspaceRoot(ctx), argumentsInJSON) {
		out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, "", payloadHash, false)
		resStr := "success"
		if err != nil {
			resStr = "error: " + err.Error()
		}
		m.recordAudit(ctx, "approval_remembered", toolName, argumentsInJSON, resStr, string(risk), "Executed under a saved rule that allows this kind of command", out)
		return out, err
	}
	if noPrompt(ctx) {
		m.recordAudit(ctx, "policy_deny", toolName, argumentsInJSON, "denied", string(risk), "Needs approval; refused inside a script run (execute_code)")
		return "", ErrNeedsApproval
	}
	if wasInterrupted && hasState {
		isResume, hasData, data := resumePayloadFrom(ctx)
		if isResume && hasData {
			if data.Approved {
				if st.ToolName != toolName || ComputePayloadHash(toolName, st.Arguments) != payloadHash {
					return "", fmt.Errorf("governance: resumed invocation does not match the approved tool and arguments")
				}
				var finalArgs string
				if data.Arguments != "" {
					finalArgs = data.Arguments
				} else {
					approvedHash := ComputePayloadHash(toolName, st.Arguments)
					if payloadHash != approvedHash {
						m.recordAudit(ctx, "approval_tamper", toolName, st.Arguments, "tamper_error", string(risk), "Tamper detected: Payload hash mismatch after approval")
						return m.buildDisapprovedResponse(toolName, st.Arguments, "Tamper detected: Payload hash mismatch after approval")
					}
					finalArgs = st.Arguments
				}
				if err := m.validateApprovedArguments(ctx, toolName, finalArgs); err != nil {
					return "", err
				}
				out, err := m.execute(ctx, toolName, finalArgs, risk, endpoint, st.ApprovalID, payloadHash, true)
				resStr := "success"
				if err != nil {
					resStr = "error: " + err.Error()
				}
				m.recordAudit(ctx, "approval_approve", toolName, finalArgs, resStr, string(risk), "Resume executed after user approval", out)
				return out, err
			}
			m.recordAudit(ctx, "approval_reject", toolName, st.Arguments, "rejected", string(risk), "Rejected by user")
			return m.buildDisapprovedResponse(toolName, st.Arguments, "Tool execution was rejected by the user")
		}
		return "", tool.StatefulInterrupt(ctx, m.interruptInfo(st.ApprovalID, toolName, st.Arguments), st)
	}

	if id, ok := m.queue.findApprovedUnconsumed(ctx, payloadHash, m.workspaceRoot(ctx)); ok {
		out, err := m.execute(ctx, toolName, argumentsInJSON, risk, endpoint, id, payloadHash, true)
		resStr := "success"
		if err != nil {
			resStr = "error: " + err.Error()
		}
		m.recordAudit(ctx, "tool_invoke", toolName, argumentsInJSON, resStr, string(risk), "Executed pre-approved unconsumed request", out)
		return out, err
	}

	if id, ok := m.queue.findPending(ctx, payloadHash, m.workspaceRoot(ctx)); ok {
		return "", tool.StatefulInterrupt(ctx, m.interruptInfo(id, toolName, argumentsInJSON),
			ToolApprovalPause{ApprovalID: id, ToolName: toolName, Arguments: argumentsInJSON, ExecutionID: executionID(ctx, m.workspaceRoot(ctx)), CheckpointID: coderuntime.CheckpointIDFromContext(ctx), Workspace: m.workspaceRoot(ctx), DefinitionID: ToolDefinitionFromContext(ctx), Patch: filePatchIntent(toolName, argumentsInJSON)})
	}

	promptMsg := fmt.Sprintf("[%s RISK] Tool call detected: %s with arguments %s. Review required.", risk, toolName, argumentsInJSON)
	if pipeDecision.Reason != "" {
		promptMsg += "\n" + pipeDecision.Reason
	}
	approvalNote := ""
	if hasAid && aid.Note != nil {
		if approvalNote = aid.Note(argumentsInJSON); approvalNote != "" {
			promptMsg += "\n" + approvalNote
		}
	}
	approvalReq := NewApprovalRequest(string(KindToolApproval), "agent_runtime", fmt.Sprintf("Approve %s execution", toolName), promptMsg)
	approvalReq.Fingerprint = payloadHash
	approvalReq.Metadata = map[string]interface{}{
		"tool_definition": ToolDefinitionFromContext(ctx),
		"execution_id":    executionID(ctx, m.workspaceRoot(ctx)),
		"session_id":      SessionIDFromContext(ctx),
		"workspace":       m.workspaceRoot(ctx),
		"call_id":         callIDFrom(ctx),
		"tool_name":       toolName,
		"arguments":       argumentsInJSON,
		"risk":            risk,
		"hash":            payloadHash,
		"approval_rule":   approvalRule,
	}
	if cp := coderuntime.CheckpointIDFromContext(ctx); cp != "" {
		approvalReq.Metadata["checkpoint_id"] = cp
	}
	if intent := filePatchIntent(toolName, argumentsInJSON); intent != nil {
		approvalReq.Metadata["patch"] = intent
		for k, v := range patchIntentMetadata(intent) {
			approvalReq.Metadata[k] = v
		}
		promptMsg += "\nPatch: " + intent.Summary + " (sha256 " + intent.Hash[:12] + "…)"
		approvalReq.Prompt = promptMsg
	}
	if approvalNote != "" {
		approvalReq.Metadata["approval_note"] = approvalNote
	}
	if len(pipeDecision.ControlTags) > 0 {
		approvalReq.PolicyTags = append(approvalReq.PolicyTags, pipeDecision.ControlTags...)
		approvalReq.Metadata["policy_tags"] = pipeDecision.ControlTags
	}
	// Shadow observation: this call is about to ask a person. Record whether the
	// relaxed policy would have skipped the prompt, so the answer can be judged
	// from real work before anything is switched on. The observation never changes
	// what happens here — the request is created either way.
	if verdict, on := m.policy.ObserveShadow(ctx, toolName); on {
		approvalReq.Metadata["shadow"] = verdict.shadowSnapshot()
		if verdict.WouldSkip {
			m.recordAuditShadow(ctx, toolName, argumentsInJSON, verdict)
		}
	}
	if pipeDecision.Reason != "" {
		approvalReq.Metadata["policy_reason"] = pipeDecision.Reason
	}
	if err := m.queue.CreateRequest(ctx, approvalReq); err != nil {
		return "", fmt.Errorf("governance: failed to create approval request: %w", err)
	}

	m.recordAudit(ctx, "approval_create", toolName, argumentsInJSON, "interrupted", string(risk), promptMsg)

	pause := ToolApprovalPause{ApprovalID: approvalReq.ID, ToolName: toolName, Arguments: argumentsInJSON, ExecutionID: executionID(ctx, m.workspaceRoot(ctx)), CheckpointID: coderuntime.CheckpointIDFromContext(ctx), Workspace: m.workspaceRoot(ctx), DefinitionID: ToolDefinitionFromContext(ctx), Patch: filePatchIntent(toolName, argumentsInJSON)}
	return "", tool.StatefulInterrupt(ctx, m.interruptInfo(approvalReq.ID, toolName, argumentsInJSON), pause)
}

// All paths to a real tool share this boundary. Veto/cancellation happens
// before admission; admission/approval/counters are committed together.
func (m *GovernanceMiddleware) execute(ctx context.Context, name, args string, risk RiskLevel, endpoint ToolInvokeFunc, approvalID, fingerprint string, grant bool) (string, error) {
	ctx = coderuntime.WithRunID(ctx, executionID(ctx, m.workspaceRoot(ctx)))
	if intent := filePatchIntent(name, args); intent != nil {
		ctx = coderuntime.WithPatchHash(ctx, intent.Hash)
	}
	var ticket string
	entered := false
	run := m.withHooks(name, func(ctx context.Context, args string) (string, error) {
		entered = true
		if grant {
			GrantOutsideDirs(m.workspaceRoot(ctx), args)
			GrantApprovedHosts(name, args)
		}
		return endpoint(ctx, args)
	}, func(ctx context.Context, _ string) error {
		var err error
		ticket, err = m.queue.admitExecution(ctx, executionID(ctx, m.workspaceRoot(ctx)), name, risk, m.policyForCall(ctx), approvalID, fingerprint, CallSignature(name, args))
		if err != nil {
			m.recordAudit(ctx, "execution_deny", name, args, "denied", string(risk), err.Error())
		}
		return err
	})
	out, err := run(ctx, args)
	if ticket != "" {
		if _, interrupted := compose.IsInterruptRerunError(err); interrupted || !entered {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if releaseErr := m.queue.releaseExecutionReservation(releaseCtx, ticket); releaseErr != nil {
				return "", fmt.Errorf("governance: release paused execution: %w", releaseErr)
			}
		}
	}
	return out, err
}

func (m *GovernanceMiddleware) recordAudit(ctx context.Context, action, toolName, arguments, result, risk, explanation string, observedOutput ...string) {
	notifyAuditObserver(ctx, action, toolName, result, risk, explanation)
	if m == nil || m.queue == nil {
		return
	}
	policySnap := m.policySnapshotWithAttestation()
	snapMap := make(map[string]string)
	snapMap["execution_id"] = executionID(ctx, m.workspaceRoot(ctx))
	if cp := coderuntime.CheckpointIDFromContext(ctx); cp != "" {
		snapMap["checkpoint_id"] = cp
	}
	if definition := ToolDefinitionFromContext(ctx); definition != "" {
		snapMap["tool_definition"] = definition
	}
	for k, v := range patchIntentMetadata(filePatchIntent(toolName, arguments)) {
		snapMap[k] = v
	}
	if len(observedOutput) > 0 {
		for k, v := range executionPatchMetadata(toolName, result, observedOutput[0]) {
			snapMap[k] = v
		}
	}
	if isVerifyToolName(toolName) && m.queue != nil {
		if len(observedOutput) > 0 {
			if code, ok := verificationExitCode(observedOutput[0]); ok {
				snapMap["verification_exit_code"] = fmt.Sprintf("%d", code)
			}
		}
		if rows, err := m.queue.QueryAudit(ctx, SessionIDFromContext(ctx)); err == nil {
			hashes := patchHashesAwaitingVerification(rows, executionID(ctx, m.workspaceRoot(ctx)))
			snapMap["covered_patch_count"] = fmt.Sprintf("%d", len(hashes))
			if len(hashes) > 0 {
				snapMap["covered_patch_hashes"] = strings.Join(hashes, ",")
				if snapMap["verification_exit_code"] == "0" {
					if root := m.workspaceRoot(ctx); root != "" {
						coderuntime.OpenJournal(root).MarkPatchesVerified(SessionIDFromContext(ctx), hashes)
					}
				}
				explanation += fmt.Sprintf("; covers %d patch(es): %s", len(hashes), strings.Join(hashes, ","))
			} else {
				explanation += "; covers no unverified file patch"
			}
		}
	}
	if policySnap != nil {
		if ctrl, ok := policySnap["control"].(map[string]any); ok {
			for k, v := range ctrl {
				snapMap[k] = fmt.Sprintf("%v", v)
			}
		}
		// Self-attestation: the preset's frozen intent next to what the policy
		// actually holds. A drift recorded here is what turns "the agent asked for
		// approvals I never configured" from a hunch into a query.
		if att, ok := policySnap["attestation"].(PolicyAttestation); ok {
			for k, v := range att.Snapshot() {
				snapMap[k] = v
			}
		}
	}
	_ = m.queue.RecordAudit(ctx, AuditEntry{
		Channel:        "governance",
		SessionID:      SessionIDFromContext(ctx),
		Action:         action,
		ToolName:       toolName,
		Arguments:      arguments,
		Result:         result,
		RiskLevel:      risk,
		PolicySnapshot: snapMap,
		Explanation:    explanation,
	})
}

// recordAuditShadow writes the observation as its own audit action. It is a
// separate action, not a field on an execution row, because a shadow record must
// never be mistaken for an enforcement decision when someone reads the trail
// later: "the policy would have skipped this" and "the policy skipped this" are
// different facts.
func (m *GovernanceMiddleware) recordAuditShadow(ctx context.Context, toolName, arguments string, v ShadowVerdict) {
	if m == nil || m.queue == nil {
		return
	}
	_ = m.queue.RecordAudit(ctx, AuditEntry{
		Channel:        "governance",
		SessionID:      SessionIDFromContext(ctx),
		Action:         "shadow_would_skip",
		ToolName:       toolName,
		Arguments:      arguments,
		Result:         "observed",
		RiskLevel:      string(RiskLow),
		PolicySnapshot: v.shadowSnapshot(),
		Explanation:    "Shadow mode: the relaxed policy would not have asked for this call. Nothing was skipped; the prompt was shown as usual.",
	})
}

func (m *GovernanceMiddleware) validateApprovedArguments(ctx context.Context, name, args string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	decision := m.pipeline.Evaluate(PipelineContext(ctx, m.policyForCall(ctx), name, args, isLikelyDynamicTool(name, m.policy)))
	if !decision.Allowed {
		return fmt.Errorf("governance: approved arguments denied by current policy: %s", decision.Reason)
	}
	return m.validators.Validate(ctx, name, args, m.policy.EffectiveRisk(name, decision))
}
