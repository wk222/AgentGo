package governance

import (
	"context"
	"testing"
)

// Two owners' declarations do not leak into each other: a Runtime that assembles
// its own plugins must be able to unload them without touching another Runtime's
// tools, and without inheriting tools it never loaded.
func TestTraitRegistriesAreIndependent(t *testing.T) {
	a, b := NewTraitRegistry(), NewTraitRegistry()
	disposeA := a.Register("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium})
	b.Register("other_edit", ToolTraits{Source: "codetools", Mutating: true})

	if _, ok := a.Of("other_edit"); ok {
		t.Fatal("registry A must not see B's declaration")
	}
	if _, ok := b.Of("code_edit"); ok {
		t.Fatal("registry B must not see A's declaration")
	}
	disposeA()
	if _, ok := a.Of("code_edit"); ok {
		t.Fatal("dispose must withdraw the declaration")
	}
	if _, ok := b.Of("other_edit"); !ok {
		t.Fatal("disposing A must not withdraw B's declaration")
	}
}

// A policy bound to a registry decides from that registry, not from the
// process-wide one: this is what makes a per-Runtime plugin set enforceable.
func TestPolicyDecidesFromItsOwnRegistry(t *testing.T) {
	t.Cleanup(RegisterToolTraits("shared_name", ToolTraits{Source: "builtin", Risk: RiskLow}))

	reg := NewTraitRegistry()
	t.Cleanup(reg.Register("shared_name", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskHigh}))
	t.Cleanup(reg.Register("plugin_writer", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	bound := BuildPolicy("balanced", t.TempDir())
	bound.Traits = reg
	unbound := BuildPolicy("balanced", t.TempDir())

	if got := bound.StaticRiskOf("shared_name"); got != RiskHigh {
		t.Errorf("bound StaticRiskOf = %s, want the registry's HIGH", got)
	}
	if got := unbound.StaticRiskOf("shared_name"); got != RiskLow {
		t.Errorf("unbound StaticRiskOf = %s, want the process-wide LOW", got)
	}
	if got := bound.surfaceOf("plugin_writer"); got != SurfaceFileEdit {
		t.Errorf("bound surface = %s, want fileEdit from the declaration", got)
	}
	if got := unbound.surfaceOf("plugin_writer"); got != SurfaceOther {
		t.Errorf("unbound surface = %s, want other: it never loaded that plugin", got)
	}

	bare := context.Background()
	if !bound.RequiresApprovalFor(bare, "plugin_writer", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Error("the bound policy must hold its own plugin's edit for approval")
	}
	if unbound.RequiresApprovalFor(bare, "plugin_writer", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Error("the unbound policy must not invent a declaration it cannot see")
	}
}

// The turn net follows the same registry: the bound policy sees a file-changing
// tool and holds it, then lets a covered turn through; a policy that cannot see
// the declaration has no mutation rule to apply either way.
func TestTurnNetReadsTheBoundRegistry(t *testing.T) {
	reg := NewTraitRegistry()
	t.Cleanup(reg.Register("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	bound := BuildPolicy("balanced", t.TempDir())
	bound.Traits = reg
	bare := context.Background()
	covered := WithTurnNet(bare, true)
	medium := ToolControlDecision{Allowed: true, Risk: RiskMedium}

	if _, rule := bound.ApprovalReasonFor(bare, "code_edit", medium); rule != ApprovalRuleMutation {
		t.Errorf("without a checkpoint the rule = %s, want mutation", rule)
	}
	if bound.RequiresApprovalFor(covered, "code_edit", medium) {
		t.Error("a covered turn should not ask before an edit its own registry declares")
	}

	unbound := BuildPolicy("balanced", t.TempDir())
	if _, rule := unbound.ApprovalReasonFor(bare, "code_edit", medium); rule != ApprovalRuleBelowThreshold {
		t.Errorf("unbound rule = %s: it must not invent a declaration it cannot see", rule)
	}
}

// The pipeline's surface classification reads the same set as the approval rules,
// so a plugin tool cannot be held by one and waved through by the other.
func TestPipelineContextCarriesTheRegistry(t *testing.T) {
	reg := NewTraitRegistry()
	t.Cleanup(reg.Register("mcp:srv__write", ToolTraits{Source: "mcp:srv", Mutating: true}))

	p := BuildPolicy("balanced", t.TempDir())
	p.Traits = reg
	p.Control.Surfaces = map[string]string{string(SurfaceMCP): "strict"}

	ctx := PipelineContext(context.Background(), p, "mcp:srv__write", "{}", false)
	if got := ctx.Control.evaluateToolCall(ctx.registry(), ctx.ToolName, false); !hasTag(got.ControlTags, "surface:mcp") {
		t.Errorf("pipeline classified the tool as %v, want the mcp surface", got.ControlTags)
	}
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}
