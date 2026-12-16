package agent

import (
	"testing"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// The visibility rules are pure functions of a SessionMode, so the declaration
// set they read has to come from the run. A plugin tool this Runtime loaded is
// offered; the same name in a Runtime that never loaded it is not.
func TestVisibilityReadsTheRunsDeclarationSet(t *testing.T) {
	decl := tools.NewDeclarations()
	t.Cleanup(decl.Declare(tools.Spec{Name: "zz_show_report", Source: "plugin", Deferred: true}))

	sm := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	if got := sm.toolAccessIn(false, decl).visibilityOf("zz_show_report"); got != toolDirect {
		t.Errorf("with the declaration: visibility = %v, want direct (no tool_search here)", got)
	}
	if got := sm.toolAccess(false).visibilityOf("zz_show_report"); got != toolHidden {
		t.Errorf("without the declaration: visibility = %v, want hidden", got)
	}
}

// A read-only canvas keeps a file-changing plugin tool out, and it is the
// declaration in the run's own set that says so — not a name heuristic.
func TestFocusedCanvasHidesADeclaredWriterFromItsOwnSet(t *testing.T) {
	decl := tools.NewDeclarations()
	t.Cleanup(decl.Declare(tools.Spec{
		Name: "zz_make_report", Source: "plugin", Deferred: true, Mutating: true, Risk: governance.RiskMedium,
	}))

	sm := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	if got := sm.toolAccessIn(true, decl).visibilityOf("zz_make_report"); got != toolHidden {
		t.Errorf("visibility = %v, want hidden: the run's declaration says it writes", got)
	}
}
