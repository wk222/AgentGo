package agent

import (
	"sort"
	"testing"

	"agentgo/internal/tools"
)

// These two functions are the rules as they were before toolAccess existed.
// They stay here as a characterization guard: the single rule may be refactored,
// but it cannot silently change what the model or a script could reach.
func oldModelVisible(name string, sm SessionMode) bool {
	if name == tools.SubmitPlanTool && !sm.offersPlanTool() {
		return false
	}
	if tools.IsStaticTool(name) {
		if allow := sm.StaticToolAllowlist(); allow != nil && !allow[name] {
			return false
		}
	} else if !sm.AllowsDynamicTool(name) {
		return false
	}
	return true
}

func oldCodeModeOffered(name string, sm SessionMode) bool {
	if name == tools.CodeModeTool || (name == tools.SubmitPlanTool && !sm.offersPlanTool()) {
		return false
	}
	allow := sm.StaticToolAllowlist()
	if allow != nil && allow[name] {
		return true
	}
	if tools.IsStaticTool(name) {
		return allow == nil
	}
	return sm.AllowsDynamicTool(name)
}

// Every profile × canvas × every name in any allowlist. The model rule must
// match exactly. The code-mode rule had one extra allowance (a name on the
// static allowlist bypassed the dynamic/read-only filter); it is compared only
// where execute_code itself is offered, because that is the only place the
// script rule was reachable. In app_matrix/focused the difference was dead
// code, and toolAccess now follows the model's stricter answer everywhere.
func TestToolAccessMatchesTheRulesItReplaced(t *testing.T) {
	names := map[string]bool{}
	for _, n := range []string{
		"", "read_workspace_file", "search_workspace", "replace_workspace_text", "create_workspace_file",
		"execute_bash", "run_batch_script", "execute_code", "submit_plan", "invoke_subagent", "run_swarm",
		"create_tool", "manage_python_env", "invoke_inner_app", "verify_process_app", "zz_dynamic_reader",
		"my_execute_bash_tool", "unknown_tool", "activate_skill", "run_workflow",
	} {
		names[n] = true
	}
	for _, profile := range allProfiles {
		for _, canvas := range allCanvases {
			sm := SessionMode{Profile: profile, Canvas: canvas}
			for name := range sm.StaticToolAllowlist() {
				names[name] = true
			}
		}
	}
	var list []string
	for n := range names {
		list = append(list, n)
	}
	sort.Strings(list)

	for _, profile := range allProfiles {
		for _, canvas := range allCanvases {
			sm := SessionMode{Profile: profile, Canvas: canvas}
			a := sm.toolAccess(true)
			codeModeExists := oldModelVisible(tools.CodeModeTool, sm)
			for _, name := range list {
				if got, want := a.reachable(name), oldModelVisible(name, sm); got != want {
					t.Errorf("model %s/%s %q: toolAccess=%v old=%v", profile, canvas, name, got, want)
				}
				if !codeModeExists {
					continue
				}
				gotCode := a.reachable(name) && name != tools.CodeModeTool
				if want := oldCodeModeOffered(name, sm); gotCode != want {
					t.Errorf("code mode %s/%s %q: toolAccess=%v old=%v", profile, canvas, name, gotCode, want)
				}
			}
		}
	}
}

func TestToolAccessSearchAndNoSearch(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	defer tools.Declare(tools.Spec{Name: "zz_deferred_reader", Source: "zz-pack", Deferred: true})()

	sm := SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}
	if got := sm.toolAccess(true).visibilityOf("zz_deferred_reader"); got != toolSearchable {
		t.Errorf("chat agent: deferred tool = %v, want searchable", got)
	}
	if got := sm.toolAccess(false).visibilityOf("zz_deferred_reader"); got != toolDirect {
		t.Errorf("agent without tool_search: deferred tool = %v, want direct", got)
	}

	focused := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	defer tools.Declare(tools.Spec{Name: "zz_deferred_writer", Source: "zz-pack", Deferred: true, Mutating: true})()
	if got := focused.toolAccess(true).visibilityOf("zz_deferred_writer"); got != toolHidden {
		t.Errorf("read-only canvas: mutating deferred tool = %v, want hidden", got)
	}
}
