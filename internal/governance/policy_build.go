package governance

import (
	"context"
	"strings"
)

// NormalizeControl fills zero-value Control with balanced preset (legacy tests / bare Policy{}).
func (p Policy) NormalizeControl() ControlPolicy {
	if p.Control.Mode != "" {
		return p.Control
	}
	return ControlPolicyFromMode(string(ControlBalanced))
}

// BuildPolicy merges control preset + static risk table for runtime middleware.
func BuildPolicy(mode string, workspaceRoot string) Policy {
	ctrl := ControlPolicyFromMode(mode)
	p := Policy{
		MaxDailyBudget: 100.0,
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

func defaultRiskTable() map[string]RiskLevel {
	return map[string]RiskLevel{
		"execute_bash":              RiskCritical,
		"shell_start":               RiskCritical,
		"execute_code":              RiskCritical, // a Python script that also calls other tools; the person sees the script
		"shell_input":               RiskMedium,   // answers a program the user already approved; it cannot start anything
		"manage_python_env":         RiskCritical,
		"manage_code_env":           RiskCritical,
		"run_uv_skill":              RiskCritical,
		"run_batch_script":          RiskCritical,
		ElevatedTool:                RiskCritical,
		"replace_workspace_text":    RiskMedium,
		"create_workspace_file":     RiskMedium,
		"create_tool":               RiskHigh,
		"define_workflow_node":      RiskHigh, // a node can carry Python and its tests run it
		"create_tool_from_template": RiskHigh,
		"mcp_filesystem":            RiskHigh,
		"execute_dynamic_tool":      RiskHigh,
		"invoke_subagent":           RiskHigh,
		"external_agent":            RiskHigh,
		"schedule_task":             RiskMedium, // arms future unattended turns
		"session_message":           RiskMedium, // starts a turn in another conversation
		"conversation_create":       RiskMedium, // adds a conversation to the user's list
		"run_swarm":                 RiskHigh,
		"workflow_trigger":          RiskMedium,
		"send_email":                RiskMedium,
		"manage_mcp_server":         RiskHigh,
		"manage_channel":            RiskMedium,
		"send_file":                 RiskHigh,
		"run_skill_script":          RiskHigh,
		"deliver_file":              RiskMedium,
		"manage_adapter":            RiskHigh,
		// Plugin tools (e.g. the codetools plugin's code_* / lsp_*) are NOT listed
		// here: a plugin declares the risk of the tools it contributes through
		// RegisterToolTraits, and StaticRisk / EffectiveRisk read it from there.
		// OpenIPA Distributed RPA & Automation Tools (5 大领域分层治理策略)
		"open_ipa_list_projects":           RiskLow,
		"open_ipa_inspect_project":         RiskLow,
		"open_ipa_validate_project":        RiskLow,
		"open_ipa_inspect_ipa_project":     RiskLow,
		"open_ipa_list_workers":            RiskLow,
		"open_ipa_list_cluster_workers":    RiskLow,
		"open_ipa_get_worker_health":       RiskLow,
		"open_ipa_get_job_detail":          RiskLow,
		"open_ipa_get_cluster_task_status": RiskLow,
		"open_ipa_get_logs":                RiskLow,
		"open_ipa_get_trace":               RiskLow,
		"open_ipa_diagnose_failure":        RiskLow,
		"open_ipa_desktop_screenshot":      RiskLow,
		"open_ipa_window_list":             RiskLow,
		"open_ipa_window_focus":            RiskLow,
		"open_ipa_step_flow":               RiskMedium,
		"open_ipa_run_flow":                RiskMedium,
		"open_ipa_run_ipa_flow":            RiskMedium,
		"open_ipa_cancel_flow":             RiskMedium,
		"open_ipa_execute_step":            RiskMedium,
		"open_ipa_execute_rpa_step":        RiskMedium,
		"open_ipa_desktop_click":           RiskMedium,
		"open_ipa_desktop_type":            RiskMedium,
		"open_ipa_dispatch_job":            RiskMedium,
		"open_ipa_dispatch_cluster_task":   RiskMedium,
	}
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
	// A session that waives approval (local red-team runs) still asks before
	// anything gets administrator rights.
	if p.SessionAutoApprove && toolName != ElevatedTool {
		return false
	}
	if p.BlockedTools != nil && p.BlockedTools[toolName] {
		return true
	}
	if contains(alwaysApproveTools, toolName) {
		return true
	}
	if p.mutationNeedsApproval(toolName) && !p.editCoveredByTurnNet(ctx, toolName) {
		return true
	}
	if pipeline.RequiresApproval && !p.editCoveredByTurnNet(ctx, toolName) {
		return true
	}
	return p.requiresApproval(toolName)
}

// EffectiveRisk returns merged risk from pipeline and static map.
func (p Policy) EffectiveRisk(toolName string, pipeline ToolControlDecision) RiskLevel {
	risk := pipeline.Risk
	if risk == "" {
		risk = RiskLow
	}
	if static := p.ToolRiskLevels[toolName]; static != "" {
		risk = maxRisk(risk, static)
	}
	if declared := declaredRisk(toolName); declared != "" {
		risk = maxRisk(risk, declared)
	}
	// A declared file-changing tool is never "low": the middleware lets low-risk
	// calls bypass approval before RequiresApprovalFor is even asked.
	if declaredMutating(toolName) {
		risk = maxRisk(risk, RiskMedium)
	}
	return risk
}
