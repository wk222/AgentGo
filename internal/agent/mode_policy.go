package agent

import (
	"strings"

	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// EnableSubagent reports whether invoke_subagent should be exposed for this mode.
func (m SessionMode) EnableSubagent() bool {
	p, c := m.normalized()
	if p == ModeRedTeam {
		return true
	}
	switch p {
	case ModeAdmin:
		return c != CanvasFocused
	case ModeAppMatrix:
		return c != CanvasFocused
	default:
		return c == CanvasDeep
	}
}

func (m SessionMode) normalized() (ModeProfile, ExecutionCanvas) {
	p, c := m.Profile, m.Canvas
	if p == ModeRedTeam && !config.ArmorBreak.On() {
		p = ModeAssistant
	}
	if p == "" {
		p = ModeAssistant
	}
	if c == "" {
		c = CanvasBalanced
	}
	return p, c
}

// StaticToolAllowlist returns allowed static tool names; nil means all registered
// static tools. It reads the process-wide declarations; a run with its own set
// uses staticToolAllowlistIn.
func (m SessionMode) StaticToolAllowlist() map[string]bool {
	return m.StaticToolAllowlistIn(tools.DefaultDeclarations())
}

// StaticToolAllowlistIn is StaticToolAllowlist reading a specific declaration set.
func (m SessionMode) StaticToolAllowlistIn(decl *tools.Declarations) map[string]bool {
	p, c := m.normalized()
	switch p {
	case ModeRedTeam:
		return nil
	case ModeAdmin:
		return nil
	case ModeAppMatrix:
		allow := map[string]bool{
			"get_current_time":              true,
			"list_workspace_dir":            true,
			"register_workflow":             true,
			"register_app":                  true,
			"register_inner_app":            true,
			"scaffold_inner_app":            true,
			"update_inner_app_file":         true,
			"read_inner_app_file":           true,
			"list_inner_app_files":          true,
			"verify_inner_app":              true,
			"build_inner_app_iteratively":   true,
			"list_inner_apps":               true,
			"invoke_inner_app":              true,
			"invoke_app_capability":         true,
			"list_matrix_orchestrations":    true,
			"get_matrix_orchestration":      true,
			"save_matrix_orchestration":     true,
			"validate_matrix_orchestration": true,
			"run_matrix_orchestration":      true,
			"register_matrix_orchestration": true,
			"topology_validate":             true,
			"register_pipeline":             true,
			"list_pipelines":                true,
			"run_pipeline":                  true,
			"register_matrix_node":          true,
			"run_workflow":                  true,
			"activate_skill":                true,
			"ask_user":                      true,
			"create_tool":                   true,
			"create_tool_from_template":     true,
			"list_dynamic_tools":            true,
			"manage_python_env":             true,
			"manage_code_env":               true,
			"run_uv_skill":                  true,
			"echo_message":                  true,
		}
		allowWorkspaceReadTools(allow)
		if c != CanvasFocused {
			allowWorkspaceActionTools(allow)
		}
		if m.EnableSubagent() {
			allow["invoke_subagent"] = true
			allow["run_swarm"] = true
		}
		allowPluginToolsForProfile(allow, p, c, decl)
		return allow
	case ModeReverse:
		allow := map[string]bool{
			"get_current_time": true,
			"ask_user":         true,
			"echo_message":     true,
			"render_ui":        true,
		}
		allowWorkspaceReadTools(allow)
		if c != CanvasFocused {
			allowWorkspaceActionTools(allow)
			allowSelfExtendTools(allow)
			allow["activate_skill"] = true
		}
		if c == CanvasDeep {
			allow["run_workflow"] = true
			allow["list_dynamic_tools"] = true
		}
		if m.EnableSubagent() {
			allow["invoke_subagent"] = true
			allow["run_swarm"] = true
		}
		allowPluginToolsForProfile(allow, p, c, decl)
		return allow
	default:
		allow := map[string]bool{
			"get_current_time": true,
			"ask_user":         true,
			"echo_message":     true,
			"render_ui":        true,
		}
		allowWorkspaceReadTools(allow)
		if c != CanvasFocused {
			allowWorkspaceActionTools(allow)
			allowSelfExtendTools(allow)
			allow["activate_skill"] = true
		}
		if offersPlanMode(p, c) {
			// The read-only canvas is the planning mode: it ends by handing the user a plan to approve.
			allow[tools.SubmitPlanTool] = true
		}
		if c == CanvasDeep {
			allow["run_workflow"] = true
			allow["list_dynamic_tools"] = true
			allow["register_inner_app"] = true
			allow["scaffold_inner_app"] = true
			allow["update_inner_app_file"] = true
			allow["read_inner_app_file"] = true
			allow["list_inner_app_files"] = true
			allow["invoke_inner_app"] = true
			allow["invoke_app_capability"] = true
			allow["list_inner_apps"] = true
			allow["verify_inner_app"] = true
			allow["build_inner_app_iteratively"] = true
		}
		if c == CanvasBalanced {
			allow["scaffold_inner_app"] = true
			allow["update_inner_app_file"] = true
			allow["read_inner_app_file"] = true
			allow["list_inner_app_files"] = true
			allow["list_inner_apps"] = true
			allow["verify_inner_app"] = true
			allow["build_inner_app_iteratively"] = true
			// How the actions of a process app are called. An app the agent just built (scaffold_process_app
			// is visible here) is of no use if it cannot call it, and the call is governed per action: a read
			// goes through, a change asks.
			allow["invoke_app_capability"] = true
		}
		if m.EnableSubagent() {
			allow["invoke_subagent"] = true
			allow["run_swarm"] = true
		}
		allowPluginToolsForProfile(allow, p, c, decl)
		return allow
	}
}

// allowPluginToolsForProfile admits tools plugins declared always-visible.
// Reverse-engineering tools (re_*) are scoped to ModeReverse (and ModeAdmin via nil allowlist)
// so ordinary chat profiles do not pay their schema token cost. File-mutating tools stay
// hidden in the read-only (focused) canvas.
func allowPluginToolsForProfile(allow map[string]bool, p ModeProfile, c ExecutionCanvas, decl *tools.Declarations) {
	for name, mutating := range decl.PluginStatic() {
		if strings.HasPrefix(name, "re_") && p != ModeReverse && p != ModeAdmin {
			continue
		}
		if !mutating || c != CanvasFocused {
			allow[name] = true
		}
	}
}

func allowWorkspaceReadTools(allow map[string]bool) {
	for _, name := range []string{
		"list_workspace_dir",
		"read_workspace_file",
		"search_workspace",
		"get_workspace_changes",
		"parse_file",
	} {
		allow[name] = true
	}
}

// allowSelfExtendTools opens the make-your-own-tools loop outside the read-only canvas: the agent may create a
// Python tool, provision the managed Python environment it runs in, and list what it has made. Every one of these
// is approval-gated by governance (create_tool is high risk, manage_python_env always asks), and the strict
// control preset blocks tool mutation outright.
func allowSelfExtendTools(allow map[string]bool) {
	for _, name := range []string{
		"create_tool",
		"create_tool_from_template",
		"list_dynamic_tools",
		"manage_python_env",
		"manage_code_env",
		"run_uv_skill",
	} {
		allow[name] = true
	}
}

func allowWorkspaceActionTools(allow map[string]bool) {
	for _, name := range []string{
		"replace_workspace_text",
		"create_workspace_file",
		"execute_bash",
		"code_verify",
		"git_status",
		"git_diff",
		"git_commit",
		"git_branch",
		"git_push",
		"execute_code",
		"shell_start",
		"shell_input",
		"shell_read",
		"shell_stop",
		"run_batch_script",
		"run_elevated",
		"computer_use", // only registered when AGENTGO_COMPUTER_USE is on
	} {
		allow[name] = true
	}
}

// AllowsDynamicTool filters toolsearch / dynamic registry entries by profile × canvas,
// reading the process-wide declarations. A run with its own set uses allowsDynamicToolIn.
func (m SessionMode) AllowsDynamicTool(name string) bool {
	return m.AllowsDynamicToolIn(name, tools.DefaultDeclarations())
}

// AllowsDynamicToolIn is AllowsDynamicTool reading a specific declaration set.
func (m SessionMode) AllowsDynamicToolIn(name string, decl *tools.Declarations) bool {
	originalName := strings.TrimSpace(name)
	name = strings.ToLower(originalName)
	if name == "" || m.deniedSet()[name] {
		return false
	}
	p, c := m.normalized()
	if p == ModeAdmin {
		return true
	}
	if c == CanvasFocused {
		return isReadOnlyDynamicTool(originalName, decl)
	}
	if p == ModeAssistant && c == CanvasBalanced {
		if strings.Contains(name, "execute_bash") {
			return false
		}
	}
	return true
}

func isReadOnlyDynamicTool(name string, decl *tools.Declarations) bool {
	if traits, ok := decl.Traits.Of(name); ok {
		if traits.Mutating || (traits.Risk != "" && traits.Risk != governance.RiskLow) {
			return false
		}
	}
	if mut, ok := decl.PluginStatic()[name]; ok {
		return !mut
	}
	// A plugin that holds a tool behind tool_search (Spec.Deferred) still declared whether it changes files; the
	// name rule below cannot know that "make_report" writes a document. Before it was deferred the tool was static
	// and the branch above kept it out of this canvas, so the declaration is read the same way here.
	if decl.IsDeferred(name) {
		if traits, ok := decl.Traits.Of(name); ok && traits.Mutating {
			return false
		}
	}
	name = strings.ToLower(name)
	if strings.Contains(name, "bash") || strings.Contains(name, "execute") ||
		strings.Contains(name, "write") || strings.Contains(name, "python") {
		return false
	}
	return true
}

// MemoryDistillScope returns the scope key used by the background distill scheduler.
func (m SessionMode) MemoryDistillScope() string {
	p, _ := m.normalized()
	return "mode:" + string(p)
}
