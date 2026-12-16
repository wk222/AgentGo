package tools

import (
	"context"
	"testing"

	"agentgo/internal/governance"
)

// A declaration is one record, not three: withdrawing it must take the visibility
// mark and the governance traits together, or a tool stays visible after its
// plugin is gone, or stays file-changing in the policy after it stopped being one.
func TestDeclareWithdrawsVisibilityAndTraitsTogether(t *testing.T) {
	d := NewDeclarations()
	dispose := d.Declare(Spec{Name: "zz_plugin_write", Source: "plugin", Static: true, Mutating: true, Risk: governance.RiskMedium})

	if !d.IsStatic("zz_plugin_write") {
		t.Fatal("a static declaration must make the tool always visible")
	}
	if tr, ok := d.Traits.Of("zz_plugin_write"); !ok || !tr.Mutating {
		t.Fatal("the same declaration must reach governance")
	}
	dispose()
	if d.IsStatic("zz_plugin_write") {
		t.Error("dispose left the tool visible")
	}
	if _, ok := d.Traits.Of("zz_plugin_write"); ok {
		t.Error("dispose left the governance traits behind")
	}
}

// Two Runtimes' declarations do not leak: unloading one owner's plugins must not
// withdraw the other's, and neither inherits tools it never loaded.
func TestDeclarationsArePerOwner(t *testing.T) {
	a, b := NewDeclarations(), NewDeclarations()
	disposeA := a.Declare(Spec{Name: "zz_shared", Source: "a", Static: true, Mutating: true})
	b.Declare(Spec{Name: "zz_shared", Source: "b", Deferred: true})

	if a.IsDeferred("zz_shared") || !b.IsDeferred("zz_shared") {
		t.Error("the two owners disagree about how the tool is offered")
	}
	disposeA()
	if a.IsStatic("zz_shared") {
		t.Error("A's dispose did not withdraw its own declaration")
	}
	if !b.IsDeferred("zz_shared") {
		t.Error("A's dispose withdrew B's declaration")
	}
	if _, ok := b.Traits.Of("zz_shared"); !ok {
		t.Error("B lost the traits its own declaration made")
	}
}

// A registry decides visibility from its own set, and the policy can be bound to
// the same one — that pairing is what keeps the approval gate and the tool list
// describing the same tool.
func TestRegistryAndPolicyShareOneDeclarationSet(t *testing.T) {
	reg := NewRegistryWithDeclarations(NewDeclarations())
	t.Cleanup(reg.Declare(Spec{Name: "zz_reg_write", Source: "codetools", Static: true, Mutating: true, Risk: governance.RiskMedium}))

	if !reg.IsStaticTool("zz_reg_write") {
		t.Fatal("the registry must see its own declaration")
	}
	if IsStaticTool("zz_reg_write") {
		t.Fatal("the process-wide set must not see another owner's declaration")
	}

	p := governance.BuildPolicy("balanced", t.TempDir())
	p.Traits = reg.Declarations().Traits
	if !p.RequiresApprovalFor(context.Background(), "zz_reg_write", governance.ToolControlDecision{Allowed: true, Risk: governance.RiskMedium}) {
		t.Error("the bound policy must hold the registry's file-changing tool")
	}
	if got := p.StaticRiskOf("zz_reg_write"); got != governance.RiskMedium {
		t.Errorf("StaticRiskOf = %s, want MEDIUM from the declaration", got)
	}
}

// The run context carries the set, so the pure mode filters read the same one the
// registry and the policy do.
func TestDeclarationsTravelWithTheRunContext(t *testing.T) {
	d := NewDeclarations()
	t.Cleanup(d.Declare(Spec{Name: "zz_ctx_tool", Source: "plugin", Deferred: true}))

	if DeclarationsFromContext(context.Background()).IsDeferred("zz_ctx_tool") {
		t.Fatal("a bare context must not see a private set")
	}
	ctx := WithDeclarations(context.Background(), d)
	if !DeclarationsFromContext(ctx).IsDeferred("zz_ctx_tool") {
		t.Fatal("the run context must carry its own set")
	}
	if DeclarationsFromContext(WithDeclarations(ctx, nil)) != d {
		t.Fatal("binding nil must leave the existing set in place")
	}
}
