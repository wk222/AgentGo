package governance

import (
	"context"
	"strings"
)

// NormalizeControl fills zero-value Control with the balanced preset. It is a
// construction-time fallback for a hand-built Policy (tests, embedders): every
// enforcement path reads Policy.Control directly, so a Policy that reaches one
// must already have been through BuildPolicy or NewGovernanceMiddleware.
func (p Policy) NormalizeControl() ControlPolicy {
	if p.Control.Mode != "" {
		return p.Control
	}
	return ControlPolicyFromMode(string(ControlBalanced))
}

// DefaultDailyBudget 是每个自然日的策略点数上限（单位：一次 critical 调用算 1 点）。
// invoke_subagent 属 critical：团队每轮完整巡检要委派约 8~12 次，上限太低会让后半天的巡检被治理层拒绝。
const DefaultDailyBudget = 300.0

// BuildPolicy merges control preset + static risk table for runtime middleware.
func BuildPolicy(mode string, workspaceRoot string) Policy {
	ctrl := ControlPolicyFromMode(mode)
	p := Policy{
		MaxDailyBudget: DefaultDailyBudget,
		Control:        ctrl,
		WorkspaceRoot:  strings.TrimSpace(workspaceRoot),
		BlockedTools:   ctrl.blockedSet(),
		ToolRiskLevels: defaultRiskTable(),
	}
	applyControlToRiskLevels(&p, ctrl)
	// Freeze the intent AFTER the preset has been fully applied: strict adds its
	// blocks inside applyControlToRiskLevels, so freezing earlier would record an
	// empty block list and "the block disappeared" could never be detected.
	p.Intent = &PolicyIntent{
		Mode:          string(ctrl.Mode),
		ApprovalTools: intentApprovalSet(ctrl),
		BlockedTools:  dedupeSorted(p.BlockedTools),
	}
	return p
}

// defaultRiskTable is the static baseline risk of every built-in tool that has
// one, derived from the built-in tool table (control_policy.go). A row with no
// risk is deliberately absent: isLikelyDynamicTool reads "not in the base table"
// as "registered at runtime", and applyControlToRiskLevels lifts the
// always-approve tools to CRITICAL when a policy is built.
//
// Plugin tools (e.g. the codetools plugin's code_* / lsp_*) are NOT listed: a
// plugin declares the risk of the tools it contributes through
// RegisterToolTraits, and StaticRisk / EffectiveRisk read it from there.
func defaultRiskTable() map[string]RiskLevel {
	out := make(map[string]RiskLevel, len(builtinToolFacts))
	for _, f := range builtinToolFacts {
		if f.risk != "" {
			out[f.name] = f.risk
		}
	}
	return out
}

func applyControlToRiskLevels(p *Policy, ctrl ControlPolicy) {
	if p == nil {
		return
	}
	if p.ToolRiskLevels == nil {
		p.ToolRiskLevels = make(map[string]RiskLevel)
	}
	for _, name := range alwaysApproveTools {
		p.ToolRiskLevels[name] = RiskCritical
	}
	if ctrl.Mode == ControlStrict {
		for _, name := range toolMutationTools {
			p.BlockedTools[name] = true
		}
		if !ctrl.AllowAgentDelegation {
			p.BlockedTools["invoke_subagent"] = true
			p.BlockedTools["run_task_graph"] = true
			p.BlockedTools["ask_member"] = true
		}
	}
	approval := ctrl.approvalSet()
	for name := range approval {
		if lvl := p.ToolRiskLevels[name]; lvl == "" || lvl == RiskLow {
			p.ToolRiskLevels[name] = RiskHigh
		}
	}
}

// WithSurfaces sets per-surface overrides and returns the policy, so a caller can
// configure one inline: p := BuildPolicy(...).WithSurfaces(...).
func (p Policy) WithSurfaces(surfaces map[string]string) Policy {
	p.Control.Surfaces = surfaces
	return p
}

// RequiresApprovalFor decides HITL after pipeline + static policy.
// A plain workspace edit may skip the prompt when the current turn has a
// checkpoint that can put the files back (see turn_net.go).
func (p Policy) RequiresApprovalFor(ctx context.Context, toolName string, pipeline ToolControlDecision) bool {
	required, _ := p.ApprovalReasonFor(ctx, toolName, pipeline)
	return required
}

// ApprovalReasonFor is the whole approval decision, in the order the rules are
// applied; the first rule that fires decides. The tag is stable so an approval
// request, an audit record or a test can name the reason without matching prose.
//
// Order matters: the session waiver comes first (but never for elevation), a
// block or an always-approve tool outranks the turn net, and the turn net only
// ever covers a plain edit or a pipeline requirement.
func (p Policy) ApprovalReasonFor(ctx context.Context, toolName string, pipeline ToolControlDecision) (bool, string) {
	switch {
	case p.SessionAutoApprove && toolName != ElevatedTool:
		// A session that waives approval (local red-team runs) still asks before
		// anything gets administrator rights.
		return false, ApprovalRuleSessionWaiver
	case p.BlockedTools != nil && p.BlockedTools[toolName]:
		return true, ApprovalRuleBlocked
	case contains(alwaysApproveTools, toolName):
		return true, ApprovalRuleAlwaysApprove
	case p.mutationNeedsApproval(toolName) && !p.editCoveredByTurnNet(ctx, toolName):
		return true, ApprovalRuleMutation
	case pipeline.RequiresApproval && !p.editCoveredByTurnNet(ctx, toolName):
		return true, ApprovalRulePipeline
	case p.requiresApproval(toolName) && !p.childRunWaived(toolName):
		return true, ApprovalRuleRisk
	}
	return false, ApprovalRuleBelowThreshold
}

// isChildRunTool is true for the tools that only hand work to a child agent of this same runtime.
// external_agent is not one of them: it runs another vendor's program outside this policy.
func isChildRunTool(toolName string) bool {
	return toolName == "invoke_subagent" || toolName == "run_task_graph" || toolName == "ask_member"
}

// childRunWaived is true when the tool only hands work to a child agent of this same runtime and the
// delegation surface is not strict. The child's own tool calls go through this policy as usual, so
// the hand-off itself does not need a prompt in the default (balanced) or open setting; a person who
// wants to approve every hand-off sets the delegation surface to strict. The static HIGH risk of
// invoke_subagent would otherwise hold it for approval in every mode.
func (p Policy) childRunWaived(toolName string) bool {
	return isChildRunTool(toolName) && p.NormalizeControl().ModeFor(SurfaceDelegation) != ControlStrict
}

// The reason tags of ApprovalReasonFor, in decision order.
const (
	ApprovalRuleSessionWaiver  = "session_waiver"
	ApprovalRuleBlocked        = "blocked"
	ApprovalRuleAlwaysApprove  = "always_approve"
	ApprovalRuleMutation       = "mutation"
	ApprovalRulePipeline       = "pipeline"
	ApprovalRuleRisk           = "risk"
	ApprovalRuleBelowThreshold = "below_threshold"
)

// EffectiveRisk returns merged risk from pipeline and static map.
func (p Policy) EffectiveRisk(toolName string, pipeline ToolControlDecision) RiskLevel {
	risk := pipeline.Risk
	if risk == "" {
		risk = RiskLow
	}
	if static := p.ToolRiskLevels[toolName]; static != "" {
		risk = maxRisk(risk, static)
	}
	if declared := p.declaredRisk(toolName); declared != "" {
		risk = maxRisk(risk, declared)
	}
	// A declared file-changing tool is never "low": the middleware lets low-risk
	// calls bypass approval before RequiresApprovalFor is even asked.
	if p.declaredMutating(toolName) {
		risk = maxRisk(risk, RiskMedium)
	}
	return risk
}
