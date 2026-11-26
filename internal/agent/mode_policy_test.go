package agent

import (
	"testing"

	"agentgo/internal/tools"
)

func TestModeAppMatrixAllowsRunWorkflow(t *testing.T) {
	sm := SessionMode{Profile: ModeAppMatrix, Canvas: CanvasBalanced}
	allow := sm.StaticToolAllowlist()
	if !allow["run_workflow"] {
		t.Fatal("app_matrix should allow run_workflow")
	}
}

func TestModeFocusedBlocksBashDynamic(t *testing.T) {
	sm := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	if sm.AllowsDynamicTool("my_execute_bash_tool") {
		t.Fatal("focused canvas should block bash-like dynamic tools")
	}
}

func TestAssistantBalancedHasCodingLoopTools(t *testing.T) {
	allow := (SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}).StaticToolAllowlist()
	for _, name := range []string{
		"read_workspace_file", "search_workspace", "replace_workspace_text",
		"create_workspace_file", "get_workspace_changes", "execute_bash", "run_batch_script",
	} {
		if !allow[name] {
			t.Fatalf("balanced assistant should allow %s", name)
		}
	}
}

func TestAssistantSelfExtendToolsFollowTheCanvas(t *testing.T) {
	names := []string{"create_tool", "create_tool_from_template", "list_dynamic_tools", "manage_python_env", "manage_code_env", "run_uv_skill"}
	for _, canvas := range []ExecutionCanvas{CanvasBalanced, CanvasDeep} {
		allow := (SessionMode{Profile: ModeAssistant, Canvas: canvas}).StaticToolAllowlist()
		for _, name := range names {
			if !allow[name] {
				t.Fatalf("%s assistant should allow %s", canvas, name)
			}
		}
	}
	focused := (SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}).StaticToolAllowlist()
	for _, name := range names {
		if focused[name] {
			t.Fatalf("focused (plan) assistant must stay read-only, but allows %s", name)
		}
	}
}

func TestAssistantFocusedIsReadOnlyWorkspaceMode(t *testing.T) {
	allow := (SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}).StaticToolAllowlist()
	for _, name := range []string{"list_workspace_dir", "read_workspace_file", "search_workspace", "get_workspace_changes"} {
		if !allow[name] {
			t.Fatalf("focused assistant should allow read tool %s", name)
		}
	}
	for _, name := range []string{"replace_workspace_text", "create_workspace_file", "execute_bash", "run_batch_script"} {
		if allow[name] {
			t.Fatalf("focused assistant should block action tool %s", name)
		}
	}
}

// An app the agent built is no use if it cannot call it, and one it cannot build is no use either. The
// canvases that can build a process app must also be able to call one; the read-only plan canvas does
// neither, except for checking an app that is already there.
func TestTheCanvasesThatBuildAProcessAppCanCallIt(t *testing.T) {
	family, err := tools.ProcessAppTools(nil) // the tools only touch the service when they are called
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range family {
		t.Cleanup(tools.Declare(pt.Spec))
	}
	for _, canvas := range []ExecutionCanvas{CanvasBalanced, CanvasDeep} {
		allow := (SessionMode{Profile: ModeAssistant, Canvas: canvas}).StaticToolAllowlist()
		for _, name := range []string{
			tools.ScaffoldProcessAppTool, tools.StartProcessAppTool, tools.VerifyProcessAppTool, "invoke_app_capability",
		} {
			if !allow[name] {
				t.Errorf("%s assistant cannot see %s", canvas, name)
			}
		}
	}
	plan := (SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}).StaticToolAllowlist()
	for _, name := range []string{tools.ScaffoldProcessAppTool, tools.StartProcessAppTool, "invoke_app_capability"} {
		if plan[name] {
			t.Errorf("the plan canvas is read-only but shows %s", name)
		}
	}
	if !plan[tools.VerifyProcessAppTool] {
		t.Error("checking an app that is already there changes nothing and should stay visible in the plan canvas")
	}
}
