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

var (
	toolMutationTools = []string{"create_tool", "create_tool_from_template", "execute_dynamic_tool", "define_workflow_node"}
	// Built-in tools that change workspace files. Plugin tools do not belong
	// here: they declare Mutating through RegisterToolTraits (tool_traits.go),
	// which the policy checks at decision time. The codetools plugin's own
	// Approver is nil in AgentGo (allow all), so governance is the only gate.
	workspaceMutationTools = []string{"replace_workspace_text", "create_workspace_file"}
	// external_agent hands the work to a program outside AgentGo's own governance (another vendor's
	// agent with its own tools), so it counts as host execution and as delegation.
	hostExecutionTools = []string{"execute_bash", "code_verify", "git_commit", "git_branch", "git_push", "shell_start", "execute_code", "run_uv_skill", "run_batch_script", ElevatedTool, "external_agent", "manage_python_env", "manage_code_env", StartProcessAppTool}
	delegationTools    = []string{"invoke_subagent", "external_agent"}
	alwaysApproveTools = []string{"execute_bash", "code_verify", "git_commit", "git_branch", "git_push", "shell_start", "execute_code", "run_uv_skill", "run_batch_script", ElevatedTool, "manage_python_env", "manage_code_env", StartProcessAppTool}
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
	surface := SurfaceOf(name)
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
