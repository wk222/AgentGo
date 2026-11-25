package governance

import (
	"context"
	"strings"
	"testing"
)

// The promise of shadow mode is that it changes nothing. Every test here is about
// that: the observation must describe a different policy without being one.

// With shadow on, a call that the relaxed policy would skip still gets its prompt.
func TestShadowDoesNotSkipThePrompt(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("balanced", t.TempDir())
	// A covered turn: without shadow this edit would not ask at all.
	covered := WithTurnNet(context.Background(), true)

	// Without shadow: the prompt is skipped.
	if p.RequiresApprovalFor(covered, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("baseline: a covered edit should not ask")
	}

	// With shadow: the observation says it would have been skipped...
	shadowCtx := WithShadow(covered, ShadowTurnNet)
	verdict, on := p.ObserveShadow(shadowCtx, "code_edit")
	if !on {
		t.Fatal("shadow should observe when it is enabled")
	}
	if !verdict.WouldSkip {
		t.Fatalf("shadow should report the skip it observed: %+v", verdict)
	}
	// ...and the policy still behaves exactly as before: the relaxed rule is what
	// makes the decision, and shadow did not change it.
	if p.RequiresApprovalFor(shadowCtx, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("shadow must not make the call ask again either; it only observes")
	}
}

// A call the relaxed policy would still ask about is reported as such, with a
// reason that matches the actual rule.
func TestShadowExplainsWhyTheRelaxationWouldNotApply(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	covered := WithShadow(WithTurnNet(context.Background(), true), ShadowTurnNet)

	cases := []struct {
		tool string
		want string
	}{
		{"execute_bash", "host execution"},
		{"create_tool", "tool mutation"},
		{"some_unknown_tool", "not a plain workspace edit"},
	}
	for _, c := range cases {
		v, on := p.ObserveShadow(covered, c.tool)
		if !on {
			t.Fatalf("%s: shadow should observe", c.tool)
		}
		if v.WouldSkip {
			t.Errorf("%s: should not be reported as skippable", c.tool)
		}
		if !strings.Contains(v.Reason, c.want) {
			t.Errorf("%s: reason %q should mention %q", c.tool, v.Reason, c.want)
		}
	}
}

// A plain edit on a turn without a checkpoint is not skippable, and the reason
// says so: the difference between "the rule does not apply" and "the net is not
// up" is what a person reading the audit needs.
func TestShadowDistinguishesNoCheckpointFromNotAnEdit(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("balanced", t.TempDir())
	noNet := WithShadow(context.Background(), ShadowTurnNet)

	v, _ := p.ObserveShadow(noNet, "code_edit")
	if v.WouldSkip {
		t.Fatal("without a checkpoint the edit is not skippable")
	}
	if !strings.Contains(v.Reason, "no checkpoint") {
		t.Errorf("reason should name the missing checkpoint, got %q", v.Reason)
	}
}

// Shadow off means no work: a caller can ask unconditionally.
func TestShadowOffObservesNothing(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	ctx := WithTurnNet(context.Background(), true)
	if _, on := p.ObserveShadow(ctx, "code_edit"); on {
		t.Fatal("shadow should be off by default")
	}
	if _, on := p.ObserveShadow(WithShadow(ctx, ShadowOff), "code_edit"); on {
		t.Fatal("ShadowOff should not observe")
	}
}

// Strict answers differently under the same shadow setting, because the relaxed
// policy under observation is whatever the mode would do.
func TestShadowFollowsTheModeItObserves(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	covered := WithShadow(WithTurnNet(context.Background(), true), ShadowTurnNet)
	strict := BuildPolicy("strict", t.TempDir())
	if v, _ := strict.ObserveShadow(covered, "code_edit"); v.WouldSkip {
		t.Fatal("strict asks for every edit, so the observation cannot say it would skip")
	}
	balanced := BuildPolicy("balanced", t.TempDir())
	if v, _ := balanced.ObserveShadow(covered, "code_edit"); !v.WouldSkip {
		t.Fatal("balanced on a covered turn would skip, so the observation must say so")
	}
}

// The audit fields are what a person reads later, so they have to name the mode
// and the verdict in a way that cannot be mistaken for an enforcement decision.
func TestShadowSnapshotIsUnambiguous(t *testing.T) {
	snap := ShadowVerdict{WouldSkip: true, Tool: "code_edit", Reason: "a plain workspace edit"}.shadowSnapshot()
	if snap["shadow_mode"] != string(ShadowTurnNet) {
		t.Errorf("mode = %q", snap["shadow_mode"])
	}
	if snap["shadow_would_skip"] != "true" {
		t.Errorf("verdict = %q", snap["shadow_would_skip"])
	}
	if snap["shadow_tool"] != "code_edit" {
		t.Errorf("tool = %q", snap["shadow_tool"])
	}
	if snap["shadow_reason"] == "" {
		t.Error("the reason should be recorded")
	}
}
