package bridge

import (
	"context"
	"log"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/capability"
	"agentgo/internal/matrixcore"
	"agentgo/internal/sessions"
)

func (h *matrixHost) onCapabilityEvent(ev capability.Event) {
	if !matrixFollowupEvent(ev.Type) {
		return
	}
	log.Printf("[capability] %s %s session=%s", ev.Type, ev.Source, ev.SessionID)
	h.maybeMatrixFollowup(ev)
}

// matrixFollowupEvent says which capability events the kernel reacts to. The
// list is deliberately in one place: every type here is a source of autonomous
// runs, and each passes the same gate. The result event this pipeline itself
// publishes is not on it, or the loop would close again.
func matrixFollowupEvent(t string) bool {
	switch t {
	case "workflow.done", "tool.compiled", "app.registered",
		"heartbeat.goal_check", "job.completed", "app.runtime_error":
		return true
	}
	return false
}

func (h *matrixHost) maybeMatrixFollowup(ev capability.Event) {
	if !agent.MatrixAutoFollowupEnabled() {
		return
	}
	runner := h.dep().AgentRunner()
	if runner == nil {
		return
	}

	// Admission happens here, once, before any tier runs. An event published
	// inside a matrix-governed run carries its chain tags; everything else
	// starts one, with the identity computed from its content.
	o := matrixOrigin(ev)
	ticket, err := h.admitMatrixEvent(ev, o)
	if err != nil || ticket == nil {
		return
	}

	go func() {
		took := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		defer cancel()
		// Whatever this run publishes is one generation further from the event
		// that started it, so the kernel can refuse a chain that never ends; and
		// every model call of this run feeds the same chain's token budget.
		ctx = matrixcore.WithOrigin(ctx, o.Next())
		ctx = h.withChainTokenObserver(ctx, o.RootID)
		ctx = sessions.AppendWorkflowLine(ctx, sessions.FormatWorkflowContext(
			"能力总线 "+ev.Type+" source="+ev.Source+" session="+ev.SessionID))

		cfg := h.dep().AgentLLMSettings()
		prompt := matrixEventPromptFromCapability(ev)

		paused := false
		defer func() {
			if paused {
				return // the kernel keeps the session until the person decides
			}
			ticket.Release()
		}()

		fu := agent.RunMatrixFollowup(ctx, agent.MatrixFollowupInput{
			Event:  ev,
			LLM:    cfg,
			Prompt: prompt,
			RunSupervisor: func(ctx context.Context, p string) (string, bool, error) {
				if !agent.MatrixSupervisorEnabled() || strings.TrimSpace(cfg.APIKey) == "" {
					return "", false, nil
				}
				sctx := matrixTraceContext(ctx, agent.MatrixCoordinatorSession)
				res, err := runner.RunMatrixSupervisor(sctx, cfg, agent.MatrixCoordinatorSession, p)
				if err != nil {
					log.Printf("[app_matrix] supervisor error: %v", err)
					return "", false, err
				}
				if res != nil && res.PendingApproval != nil {
					h.matrixRegisterPause(res, ev, p)
					log.Printf("[app_matrix] supervisor paused for approval: %s", res.PendingApproval.ApprovalID)
					return strings.TrimSpace(res.Content), true, nil
				}
				if res != nil {
					log.Printf("[app_matrix] supervisor done (%d chars)", len(res.Content))
					return strings.TrimSpace(res.Content), false, nil
				}
				return "", false, nil
			},
			RunCompose: func(ctx context.Context, e capability.Event) (string, string, bool) {
				if !agent.MatrixComposeEnabled() {
					return "", "", false
				}
				st, err := h.RunMatrixCompose(ctx, e)
				if err != nil {
					log.Printf("[app_matrix] compose error: %v", err)
					return "", err.Error(), false
				}
				if st == nil {
					return "", "", false
				}
				summary := strings.TrimSpace(st.Summary)
				if summary == "" && st.ExecOutput != "" {
					summary = strings.TrimSpace(st.ExecOutput)
				}
				log.Printf("[app_matrix] compose action=%s target=%s", st.PlanAction, st.PlanTarget)
				return summary, st.Error, summary != "" || st.Error != ""
			},
			RunLegacy: func(ctx context.Context, p string) (string, error) {
				s := h.matrixLegacyFollowup(ctx, runner, ev)
				return s, nil
			},
		})

		if fu.Stopped {
			paused = true
			h.recordMatrixRun(ev, o, matrixFollowupTierName(fu.TierUsed), matrixcore.OutcomePaused, "", time.Since(took), matrixSummaryHint(fu.Summary))
			return
		}
		switch {
		case fu.Summary != "":
			h.recordMatrixRun(ev, o, matrixFollowupTierName(fu.TierUsed), matrixcore.OutcomeRan, fu.Error, time.Since(took), matrixSummaryHint(fu.Summary))
			h.publishMatrixOrchestrated(ev, fu.Summary, fu.Error)
			if ev.Type == "heartbeat.goal_check" {
				h.dep().RouteAttention(AttentionEvent{
					Source:    "heartbeat",
					Category:  "digest",
					Title:     "定时目标巡检摘要",
					Body:      fu.Summary,
					SessionID: ev.SessionID,
					Priority:  "normal",
				})
			}
		case fu.Error != "":
			h.recordMatrixRun(ev, o, matrixFollowupTierName(fu.TierUsed), matrixcore.OutcomeFailed, fu.Error, time.Since(took), 0)
		default:
			h.recordMatrixRun(ev, o, matrixFollowupTierName(fu.TierUsed), matrixcore.OutcomeEmpty, "", time.Since(took), 0)
		}
	}()
}

func matrixEventPromptFromCapability(ev capability.Event) string {
	payload := map[string]string{}
	switch ev.Type {
	case "workflow.done":
		payload["workflow"] = ev.Source
		payload["output"] = ev.Payload["output"]
	case "tool.compiled":
		payload["tool"] = ev.Source
	case "app.registered":
		payload["app"] = ev.Source
	case "heartbeat.goal_check":
		payload["goal"] = ev.Payload["goal"]
	case "job.completed":
		payload["job"] = ev.Payload["name"]
		payload["job_status"] = ev.Payload["status"]
	case "app.runtime_error":
		payload["app"] = ev.Source
		payload["error"] = ev.Payload["error"]
	default:
		payload["detail"] = ev.Type
	}
	for k, v := range ev.Payload {
		if _, ok := payload[k]; !ok {
			payload[k] = v
		}
	}
	// The chain tags are for the kernel, not the model.
	delete(payload, matrixcore.KeyRoot)
	delete(payload, matrixcore.KeyDepth)
	return agent.MatrixEventPrompt(ev.Type, ev.Source, ev.SessionID, payload)
}

// matrixOrigin reads the follow-up chain an event was published in, or starts
// a new one. Workflow output published by a matrix-governed run carries
// matrix_root/matrix_depth tags; without them every event would be born at
// depth 0, the chain would never deepen, and the depth limit could never fire.
func matrixOrigin(ev capability.Event) matrixcore.Origin {
	if o, ok := matrixcore.OriginFromPayload(ev.Payload); ok {
		o.EventID = matrixcore.Identity(matrixcore.Event{
			Type: ev.Type, Source: ev.Source, SessionID: ev.SessionID, Payload: ev.Payload,
		})
		return o
	}
	return agent.MatrixEventOrigin(ev.Type, ev.Source, ev.SessionID, ev.Payload)
}

func (h *matrixHost) matrixLegacyFollowup(ctx context.Context, runner *agent.Runner, ev capability.Event) string {
	prompt := matrixEventPromptFromCapability(ev)
	if prompt == "" {
		return ""
	}
	cfg := h.dep().AgentLLMSettings()
	mctx := agent.WithSessionMode(
		agent.BindRunContext(ctx, agent.MatrixCoordinatorSession),
		agent.SessionMode{Profile: agent.ModeAppMatrix, Canvas: agent.CanvasDeep},
	)
	res, err := runner.Generate(mctx, cfg, agent.MatrixCoordinatorSession, prompt, nil)
	if err != nil {
		log.Printf("[app_matrix] coordinator error: %v", err)
		return ""
	}
	if res != nil {
		return res.Content
	}
	return ""
}

func (h *matrixHost) publishMatrixOrchestrated(ev capability.Event, summary, orchErr string) {
	log.Printf("[app_matrix] coordinator replied (%d chars)", len(summary))
	// The result is published as an event, not re-queued as a task. Re-queuing
	// ran the coordinator's own summary as a new instruction, which could
	// publish another workflow result and start the whole loop again; the depth
	// limit would eventually stop it, but only after spending the tokens.
	if h.dep().CapabilityBus() != nil {
		h.dep().CapabilityBus().Publish(capability.Event{
			Type: "matrix.orchestrated", Source: ev.Source, SessionID: ev.SessionID,
			Payload: map[string]string{
				"summary": summary, "event_type": ev.Type, "error": orchErr,
			},
		})
	}
}

func (rt *Runtime) AgentLLMSettings() agent.LLMSettings {
	cfg := rt.LLMConfig()
	return cfg.agentSettings()
}
