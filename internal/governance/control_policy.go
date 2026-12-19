package governance

import (
	"strings"
)

// ControlMode mirrors PyBot AgentControlPolicy presets.
type ControlMode string

const (
	ControlStrict   ControlMode = "strict"
	ControlBalanced ControlMode = "balanced"
	ControlOpen     ControlMode = "open"
)

// ControlPolicy is the product-facing governance surface (strict / balanced / open).
type ControlPolicy struct {
	Mode                         ControlMode `json:"mode"`
	BlockedTools                 []string    `json:"blocked_tools,omitempty"`
	BlockedDynamicTools          []string    `json:"blocked_dynamic_tools,omitempty"`
	ApprovalRequiredTools        []string    `json:"approval_required_tools,omitempty"`
	ApprovalRequiredDynamicTools bool        `json:"approval_required_dynamic_tools"`
	AllowDynamicTools            bool        `json:"allow_dynamic_tools"`
	AllowToolMutation            bool        `json:"allow_tool_mutation"`
	AllowAgentDelegation         bool        `json:"allow_agent_delegation"`
	MaxSubagentDepth             int         `json:"max_subagent_depth"`
	MaxCallsPerTool              int         `json:"max_calls_per_tool"`
	StuckLoopWarningThreshold    int         `json:"stuck_loop_warning_threshold"`
	StuckLoopKillThreshold       int         `json:"stuck_loop_kill_threshold"`
	// Surfaces holds per-surface overrides of Mode: "hostShell": "strict" keeps
	// commands on a short leash while file edits stay relaxed. An absent surface
	// uses Mode. A surface may change when a call needs a human click; it can never
	// make a blocked tool runnable (see surface.go).
	Surfaces map[string]string `json:"surfaces,omitempty"`
}

// ToolControlDecision is one pipeline stage outcome.
type ToolControlDecision struct {
	Allowed          bool
	Risk             RiskLevel
	RequiresApproval bool
	Reason           string
	ControlTags      []string
	// GrantDirs are the folders outside the workspace this call needs; once the
	// user approves the call they are granted for the rest of the run
	// (pathgrant), so the tools' path jails accept them.
	GrantDirs []string
	// GrantHosts are the private-network hosts this call needs the person to allow (HostPolicyStage); once the
	// call is approved they join the allowed list (hostgrant) for good.
	GrantHosts []string
}

// builtinToolFact is one row of the built-in tool table: the single declaration
// of what the policy knows about a tool before any per-call analysis. The
// category lists below and the static risk table (defaultRiskTable) are derived
// from it, so a tool cannot be host execution in one place and unknown in
// another.
//
// Plugin tools are deliberately not listed: they declare themselves through
// RegisterToolTraits (tool_traits.go), which the policy reads at decision time.
// The codetools plugin's own Approver is nil in AgentGo (allow all), so
// governance is the only gate for them.
type builtinToolFact struct {
	name string
	// risk is the tool's entry in the static risk table. Empty means the table
	// does not list it: the categories below still govern the tool, and
	// applyControlToRiskLevels lifts an always-approve tool to CRITICAL when a
	// policy is built.
	risk RiskLevel
	// toolMutation changes what the agent can do later: new tools, new workflow nodes.
	toolMutation bool
	// workspaceMutation changes files inside the workspace, which a turn checkpoint can put back.
	workspaceMutation bool
	// hostExecution runs a program on the machine; a rollback cannot undo what it does.
	hostExecution bool
	// delegation hands the work to another agent or another vendor's program.
	delegation bool
	// alwaysApprove is the second floor: no mode and no surface override waives
	// the prompt for this tool (see surface.go).
	alwaysApprove bool
}

// builtinToolFacts is that table. Row order matters: the derived lists keep it,
// and the preset's ApprovalRequiredTools and SurfaceExamples show the first few.
var builtinToolFacts = []builtinToolFact{
	// Host execution. external_agent hands the work to a program outside AgentGo's own governance (another
	// vendor's agent with its own tools), so it counts as host execution and as delegation, but it is not on
	// the always-approve floor. The tools with no static risk are lifted to CRITICAL when a policy is built.
	{name: "execute_bash", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: "code_verify", hostExecution: true, alwaysApprove: true},
	{name: "git_commit", hostExecution: true, alwaysApprove: true},
	{name: "git_branch", hostExecution: true, alwaysApprove: true},
	{name: "git_push", hostExecution: true, alwaysApprove: true},
	{name: "shell_start", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: "execute_code", risk: RiskCritical, hostExecution: true, alwaysApprove: true}, // a Python script that also calls other tools; the person sees the script
	{name: "run_uv_skill", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: "run_batch_script", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: ElevatedTool, risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: "invoke_subagent", risk: RiskHigh, delegation: true},
	{name: "run_task_graph", risk: RiskHigh, delegation: true}, // the same hand-off, many members at once
	{name: "ask_member", risk: RiskHigh, delegation: true},     // a member runs another member for a question
	{name: "external_agent", risk: RiskHigh, hostExecution: true, delegation: true},
	{name: "manage_python_env", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: "manage_code_env", risk: RiskCritical, hostExecution: true, alwaysApprove: true},
	{name: StartProcessAppTool, hostExecution: true, alwaysApprove: true},
	// Tool mutation. A workflow node can carry Python and its contract tests run it.
	{name: "create_tool", risk: RiskHigh, toolMutation: true},
	{name: "create_tool_from_template", risk: RiskHigh, toolMutation: true},
	{name: "execute_dynamic_tool", risk: RiskHigh, toolMutation: true},
	{name: "define_workflow_node", risk: RiskHigh, toolMutation: true},
	// Workspace mutation.
	{name: "replace_workspace_text", risk: RiskMedium, workspaceMutation: true},
	{name: "create_workspace_file", risk: RiskMedium, workspaceMutation: true},
	// Risk only: no category, so every surface and preset treats them as ordinary tools.
	{name: "shell_input", risk: RiskMedium}, // answers a program the user already approved; it cannot start anything
	{name: "mcp_filesystem", risk: RiskHigh},
	{name: "schedule_task", risk: RiskMedium},       // arms future unattended turns
	{name: "team_profile", risk: RiskMedium},        // rewrites what every agent of a project's team is told
	{name: "session_message", risk: RiskMedium},     // starts a turn in another conversation
	{name: "conversation_create", risk: RiskMedium}, // adds a conversation to the user's list
	{name: "run_swarm", risk: RiskHigh},
	{name: "workflow_trigger", risk: RiskMedium},
	{name: "send_email", risk: RiskMedium},
	{name: "manage_mcp_server", risk: RiskHigh},
	{name: "manage_channel", risk: RiskMedium},
	{name: "send_file", risk: RiskHigh},
	{name: "run_skill_script", risk: RiskHigh},
	{name: "deliver_file", risk: RiskMedium},
	{name: "manage_adapter", risk: RiskHigh},
	// OpenIPA Distributed RPA & Automation Tools (5 大领域分层治理策略)
	{name: "open_ipa_list_projects", risk: RiskLow},
	{name: "open_ipa_inspect_project", risk: RiskLow},
	{name: "open_ipa_validate_project", risk: RiskLow},
	{name: "open_ipa_inspect_ipa_project", risk: RiskLow},
	{name: "open_ipa_list_workers", risk: RiskLow},
	{name: "open_ipa_list_cluster_workers", risk: RiskLow},
	{name: "open_ipa_get_worker_health", risk: RiskLow},
	{name: "open_ipa_get_job_detail", risk: RiskLow},
	{name: "open_ipa_get_cluster_task_status", risk: RiskLow},
	{name: "open_ipa_get_logs", risk: RiskLow},
	{name: "open_ipa_get_trace", risk: RiskLow},
	{name: "open_ipa_diagnose_failure", risk: RiskLow},
	{name: "open_ipa_desktop_screenshot", risk: RiskLow},
	{name: "open_ipa_window_list", risk: RiskLow},
	{name: "open_ipa_window_focus", risk: RiskLow},
	{name: "open_ipa_step_flow", risk: RiskMedium},
	{name: "open_ipa_run_flow", risk: RiskMedium},
	{name: "open_ipa_run_ipa_flow", risk: RiskMedium},
	{name: "open_ipa_cancel_flow", risk: RiskMedium},
	{name: "open_ipa_execute_step", risk: RiskMedium},
	{name: "open_ipa_execute_rpa_step", risk: RiskMedium},
	{name: "open_ipa_desktop_click", risk: RiskMedium},
	{name: "open_ipa_desktop_type", risk: RiskMedium},
	{name: "open_ipa_dispatch_job", risk: RiskMedium},
	{name: "open_ipa_dispatch_cluster_task", risk: RiskMedium},
}

func toolNamesWhere(keep func(builtinToolFact) bool) []string {
	var out []string
	for _, f := range builtinToolFacts {
		if keep(f) {
			out = append(out, f.name)
		}
	}
	return out
}

var (
	toolMutationTools      = toolNamesWhere(func(f builtinToolFact) bool { return f.toolMutation })
	workspaceMutationTools = toolNamesWhere(func(f builtinToolFact) bool { return f.workspaceMutation })
	hostExecutionTools     = toolNamesWhere(func(f builtinToolFact) bool { return f.hostExecution })
	delegationTools        = toolNamesWhere(func(f builtinToolFact) bool { return f.delegation })
	alwaysApproveTools     = toolNamesWhere(func(f builtinToolFact) bool { return f.alwaysApprove })
)

// ControlPolicyFromMode returns a preset aligned with PyBot agent_control.py.
func ControlPolicyFromMode(mode string) ControlPolicy {
	m := ControlMode(strings.TrimSpace(strings.ToLower(mode)))
	switch m {
	case ControlOpen:
		return ControlPolicy{
			Mode:                      ControlOpen,
			ApprovalRequiredTools:     nil,
			AllowDynamicTools:         true,
			AllowToolMutation:         true,
			AllowAgentDelegation:      true,
			MaxSubagentDepth:          4,
			MaxCallsPerTool:           30,
			StuckLoopWarningThreshold: 4,
			StuckLoopKillThreshold:    8,
		}
	case ControlStrict:
		return ControlPolicy{
			Mode:                      ControlStrict,
			ApprovalRequiredTools:     append([]string{}, workspaceMutationTools...),
			AllowDynamicTools:         false,
			AllowToolMutation:         false,
			AllowAgentDelegation:      false,
			MaxSubagentDepth:          2,
			MaxCallsPerTool:           16,
			StuckLoopWarningThreshold: 2,
			StuckLoopKillThreshold:    4,
		}
	default:
		return ControlPolicy{
			Mode:                         ControlBalanced,
			ApprovalRequiredTools:        append(append(append([]string{}, toolMutationTools...), workspaceMutationTools...), hostExecutionTools...),
			AllowDynamicTools:            true,
			AllowToolMutation:            true,
			AllowAgentDelegation:         true,
			ApprovalRequiredDynamicTools: true,
			MaxSubagentDepth:             3,
			MaxCallsPerTool:              20,
			StuckLoopWarningThreshold:    3,
			StuckLoopKillThreshold:       6,
		}
	}
}

func (c ControlPolicy) blockedSet() map[string]bool {
	out := make(map[string]bool)
	for _, n := range c.BlockedTools {
		if n = strings.TrimSpace(n); n != "" {
			out[n] = true
		}
	}
	return out
}

func (c ControlPolicy) approvalSet() map[string]bool {
	out := make(map[string]bool)
	for _, n := range alwaysApproveTools {
		out[n] = true
	}
	for _, n := range c.ApprovalRequiredTools {
		if n = strings.TrimSpace(n); n != "" {
			out[n] = true
		}
	}
	if c.Mode == ControlBalanced {
		for _, n := range toolMutationTools {
			out[n] = true
		}
		for _, n := range hostExecutionTools {
			out[n] = true
		}
		for _, n := range workspaceMutationTools {
			out[n] = true
		}
	}
	return out
}

// EvaluateToolCall applies control-policy rules before HITL (risk + allow/deny).
func (c ControlPolicy) EvaluateToolCall(toolName string, isDynamic bool) ToolControlDecision {
	return c.evaluateToolCall(defaultTraits, toolName, isDynamic)
}

func (c ControlPolicy) evaluateToolCall(reg *TraitRegistry, toolName string, isDynamic bool) ToolControlDecision {
	name := strings.TrimSpace(toolName)
	tags := classifyTags(name, isDynamic)
	if name == "" {
		return ToolControlDecision{
			Allowed: false, Risk: RiskHigh, Reason: "工具调用缺少名称", ControlTags: []string{"invalid"},
		}
	}
	if c.blockedSet()[name] {
		return ToolControlDecision{
			Allowed: false, Risk: RiskCritical, Reason: "工具被控制策略禁用: " + name,
			ControlTags: append(tags, "blocked"),
		}
	}
	if isDynamic && !c.AllowDynamicTools {
		return ToolControlDecision{
			Allowed: false, Risk: RiskHigh, Reason: "当前策略禁止执行动态注册工具",
			ControlTags: append(tags, "dynamic-disabled"),
		}
	}
	for _, bt := range c.BlockedDynamicTools {
		if isDynamic && strings.TrimSpace(bt) == name {
			return ToolControlDecision{
				Allowed: false, Risk: RiskHigh, Reason: "动态工具被策略禁用: " + name,
				ControlTags: append(tags, "blocked-dynamic"),
			}
		}
	}
	if contains(toolMutationTools, name) && !c.AllowToolMutation {
		return ToolControlDecision{
			Allowed: false, Risk: RiskCritical, Reason: "当前策略禁止创建/修改工具: " + name,
			ControlTags: append(tags, "tool-mutation-disabled"),
		}
	}
	if contains(delegationTools, name) && !c.AllowAgentDelegation {
		return ToolControlDecision{
			Allowed: false, Risk: RiskCritical, Reason: "当前策略禁止子智能体委派",
			ControlTags: append(tags, "delegation-disabled"),
		}
	}
	risk := classifyRisk(name, isDynamic)
	// The approval gate follows the tool's surface, so the same policy can hold
	// commands tight while letting workspace edits through (surface.go). A surface
	// only moves this line; the "not allowed" returns above are unaffected.
	surface := surfaceOfIn(reg, name)
	effectiveMode := c.ModeFor(surface)
	req := c.approvalSetFor(surface, name)[name] || (isDynamic && c.ApprovalRequiredDynamicTools)
	if effectiveMode == ControlOpen && !contains(alwaysApproveTools, name) {
		req = false
	}
	if surface != SurfaceOther {
		tags = append(tags, "surface:"+string(surface))
	}
	return ToolControlDecision{
		Allowed: true, Risk: risk, RequiresApproval: req, ControlTags: tags,
	}
}

func classifyRisk(name string, isDynamic bool) RiskLevel {
	if contains(delegationTools, name) {
		return RiskCritical
	}
	if contains(toolMutationTools, name) || contains(hostExecutionTools, name) {
		return RiskHigh
	}
	if contains(workspaceMutationTools, name) {
		return RiskMedium
	}
	if isDynamic {
		return RiskMedium
	}
	return RiskLow
}

func classifyTags(name string, isDynamic bool) []string {
	var tags []string
	if isDynamic {
		tags = append(tags, "dynamic")
	}
	if contains(toolMutationTools, name) {
		tags = append(tags, "tool-mutation")
	}
	if contains(delegationTools, name) {
		tags = append(tags, "delegation")
	}
	if contains(hostExecutionTools, name) {
		tags = append(tags, "host-exec")
	}
	if contains(workspaceMutationTools, name) {
		tags = append(tags, "workspace-mutation")
	}
	return tags
}

func contains(list []string, name string) bool {
	for _, x := range list {
		if x == name {
			return true
		}
	}
	return false
}

// ToMap exposes policy for settings UI / diagnostics.
func (c ControlPolicy) ToMap() map[string]any {
	return map[string]any{
		"mode":                            string(c.Mode),
		"allow_dynamic_tools":             c.AllowDynamicTools,
		"allow_tool_mutation":             c.AllowToolMutation,
		"allow_agent_delegation":          c.AllowAgentDelegation,
		"approval_required_dynamic_tools": c.ApprovalRequiredDynamicTools,
		"max_subagent_depth":              c.MaxSubagentDepth,
		"max_calls_per_tool":              c.MaxCallsPerTool,
		"stuck_loop_warning_threshold":    c.StuckLoopWarningThreshold,
		"stuck_loop_kill_threshold":       c.StuckLoopKillThreshold,
		"blocked_tools":                   c.BlockedTools,
		"approval_required_tools":         c.ApprovalRequiredTools,
	}
}
