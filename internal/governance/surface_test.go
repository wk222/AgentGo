package governance

import (
	"context"
	"testing"
)

// A surface override moves the approval gate for its own tools and leaves every
// other surface alone. This is the whole point: shell tight while edits are loose.
func TestASurfaceOverrideOnlyMovesItsOwnTools(t *testing.T) {
	p := BuildPolicy("open", t.TempDir())
	p = p.WithSurfaces(map[string]string{
		string(SurfaceHostShell): string(ControlBalanced),
	})

	// The shell surface is now balanced, so a command asks.
	if !p.RequiresApprovalFor(context.Background(), "execute_bash", ToolControlDecision{}) {
		t.Error("hostShell=balanced should hold a command for approval")
	}
	// A workspace edit is unaffected: the global mode is still open.
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))
	if p.RequiresApprovalFor(WithTurnNet(context.Background(), true), "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Error("fileEdit should stay open; only hostShell was overridden")
	}
}

// The reverse: edits become strict while commands stay open.
func TestFileEditCanBeStricterThanTheGlobalMode(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("open", t.TempDir())
	p = p.WithSurfaces(map[string]string{string(SurfaceFileEdit): string(ControlStrict)})

	// Even with a checkpoint, strict fileEdit asks: the override is the ask.
	if !p.RequiresApprovalFor(WithTurnNet(context.Background(), true), "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Error("fileEdit=strict must ask for every edit, checkpoint or not")
	}
}

// The floor: a surface cannot make a blocked tool runnable. Otherwise
// "computer: open" would be a way around a rule someone set on purpose.
func TestASurfaceCannotUnblockATool(t *testing.T) {
	p := BuildPolicy("strict", t.TempDir())
	p = p.WithSurfaces(map[string]string{string(SurfaceToolMutation): string(ControlOpen)})

	// create_tool is blocked by strict, and stays blocked whatever toolMutation says.
	if !p.BlockedTools["create_tool"] {
		t.Fatal("strict should block create_tool")
	}
	d := p.NormalizeControl().EvaluateToolCall("create_tool", false)
	if d.Allowed {
		t.Fatal("a surface override must not make a blocked tool runnable")
	}
}

// The always-approve list is a floor too: no surface setting lets a command skip
// the prompt entirely.
func TestASurfaceCannotWaiveTheAlwaysApproveFloor(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	p = p.WithSurfaces(map[string]string{string(SurfaceHostShell): string(ControlOpen)})

	if !p.RequiresApprovalFor(context.Background(), "execute_bash", ToolControlDecision{}) {
		t.Fatal("execute_bash always asks, whatever the hostShell surface says")
	}
}

// Tools are classified by what they do, so a new tool lands in the right surface
// without anyone maintaining a second list.
func TestSurfaceOfClassifiesByBehaviour(t *testing.T) {
	t.Cleanup(RegisterToolTraits("mcp:connector__do", ToolTraits{Source: "mcp:connector", Risk: RiskLow}))
	t.Cleanup(RegisterToolTraits("plugin_writer", ToolTraits{Source: "someplugin", Mutating: true, Risk: RiskMedium}))

	cases := map[string]Surface{
		"execute_bash":          SurfaceHostShell,
		"run_elevated":          SurfaceHostShell,
		"create_tool":           SurfaceToolMutation,
		"define_workflow_node":  SurfaceToolMutation,
		"invoke_subagent":       SurfaceDelegation,
		"run_task_graph":        SurfaceDelegation,
		"ask_member":            SurfaceDelegation,
		"external_agent":        SurfaceDelegation,
		"computer_use":          SurfaceComputer,
		"mcp:connector__do":     SurfaceMCP,
		"plugin_writer":         SurfaceFileEdit,
		"create_workspace_file": SurfaceFileEdit,
		"read_workspace_file":   SurfaceOther,
		"search_workspace":      SurfaceOther,
		"":                      SurfaceOther,
	}
	for tool, want := range cases {
		if got := SurfaceOf(tool); got != want {
			t.Errorf("SurfaceOf(%q) = %s, want %s", tool, got, want)
		}
	}
}

// An unknown or malformed override is ignored rather than silently becoming
// something else.
func TestAnInvalidSurfaceValueFallsBackToTheGlobalMode(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	p = p.WithSurfaces(map[string]string{
		string(SurfaceHostShell): "banana",
		string(SurfaceFileEdit):  "",
	})
	for _, s := range []Surface{SurfaceHostShell, SurfaceFileEdit} {
		if got := p.NormalizeControl().ModeFor(s); got != ControlBalanced {
			t.Errorf("%s: invalid override should fall back to balanced, got %s", s, got)
		}
	}
}

// An absent override means "same as the global mode", which is what keeps an
// unconfigured install behaving exactly as before.
func TestNoOverridesMeansTheGlobalModeEverywhere(t *testing.T) {
	for _, mode := range []string{"strict", "balanced", "open"} {
		p := BuildPolicy(mode, t.TempDir())
		for _, s := range AllSurfaces {
			if got := p.NormalizeControl().ModeFor(s); string(got) != mode {
				t.Errorf("%s: %s should fall back to %s, got %s", mode, s, mode, got)
			}
		}
	}
}

// The decision carries the surface as a tag, so an audit row says which rule was
// applied without anyone having to re-derive it from the tool name later.
func TestTheDecisionNamesItsSurface(t *testing.T) {
	for tool, want := range map[string]string{
		"execute_bash":        "surface:hostShell",
		"create_tool":         "surface:toolMutation",
		"read_workspace_file": "",
	} {
		d := ControlPolicyFromMode("balanced").EvaluateToolCall(tool, false)
		found := ""
		for _, tag := range d.ControlTags {
			if len(tag) > len("surface:") && tag[:len("surface:")] == "surface:" {
				found = tag
			}
		}
		if found != want {
			t.Errorf("%s: surface tag = %q, want %q", tool, found, want)
		}
	}
}
