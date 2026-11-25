package bridge

import (
	"strings"
	"testing"

	"agentgo/internal/governance"
)

// A surface override survives a save and reaches the policy the runtime enforces,
// which is the whole point: a setting that only lives in the reply is not a setting.
func TestSurfacesRoundTripThroughTheConfig(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	out := svc.SetGovernanceSurfaces(map[string]string{
		string(governance.SurfaceHostShell): string(governance.ControlStrict),
	})
	if out["success"] != true {
		t.Fatalf("set failed: %+v", out)
	}

	got := svc.GetGovernancePolicy()
	surfaces, _ := got["surfaces"].(map[string]string)
	if surfaces[string(governance.SurfaceHostShell)] != "strict" {
		t.Fatalf("surfaces did not stick: %+v", got["surfaces"])
	}
	// The enforced policy honours it: a command asks even though the global mode is
	// not strict.
	if !rt.agentRunner.EffectivePolicy().RequiresApprovalFor(t.Context(), "execute_bash", governance.ToolControlDecision{}) {
		t.Error("the running policy should hold execute_bash under hostShell=strict")
	}
}

// An unknown surface or mode is refused, so a typo cannot look applied.
func TestBadSurfaceSettingsAreRejected(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	if out := svc.SetGovernanceSurfaces(map[string]string{"nonsense": "strict"}); out["success"] != false {
		t.Errorf("an unknown surface should be refused: %+v", out)
	}
	out := svc.SetGovernanceSurfaces(map[string]string{string(governance.SurfaceHostShell): "banana"})
	if out["success"] != false {
		t.Errorf("an unknown mode should be refused: %+v", out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "unknown mode") {
		t.Errorf("the error should name the problem: %+v", out)
	}
}

// Clearing restores "every surface follows the global mode", so a person can back
// out of a per-surface setup without editing a file.
func TestClearingSurfacesRestoresTheGlobalMode(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	svc.SetGovernanceSurfaces(map[string]string{string(governance.SurfaceFileEdit): string(governance.ControlStrict)})
	out := svc.SetGovernanceSurfaces(map[string]string{})
	if out["success"] != true {
		t.Fatalf("clear failed: %+v", out)
	}
	got := svc.GetGovernancePolicy()
	if s, _ := got["surfaces"].(map[string]string); len(s) != 0 {
		t.Fatalf("surfaces should be empty: %v", s)
	}
	for _, s := range governance.AllSurfaces {
		if mode := rt.buildGovernancePolicyLocked().NormalizeControl().ModeFor(s); mode != governance.ControlBalanced {
			t.Errorf("%s should be back on balanced, got %s", s, mode)
		}
	}
}

// The reply carries the surface list and what each covers, so the settings page
// does not have to hard-code either.
func TestThePolicyReplyDescribesSurfaces(t *testing.T) {
	rt := boot(t)
	got := (&AppService{rt: rt}).GetGovernancePolicy()

	names, _ := got["surface_names"].([]governance.Surface)
	if len(names) == 0 {
		t.Fatalf("surface_names missing: %+v", got)
	}
	examples, _ := got["surface_examples"].(map[string][]string)
	if len(examples[string(governance.SurfaceHostShell)]) == 0 {
		t.Errorf("hostShell should name example tools: %v", examples)
	}
}
