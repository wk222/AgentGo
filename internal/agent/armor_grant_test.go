package agent

import (
	"context"
	"testing"

	"agentgo/internal/governance"
)

// New runner with a balanced policy and a given profile, for the grant tests.
func grantRig(t *testing.T, profile ModeProfile) (*Runner, context.Context) {
	t.Helper()
	r := &Runner{policy: governance.BuildPolicy("balanced", t.TempDir())}
	ctx := WithSessionMode(BindRunContext(context.Background(), "s_grant"), SessionMode{Profile: profile, Canvas: CanvasBalanced})
	return r, ctx
}

// The card is the approval. Before it is answered, the session runs under the ordinary policy:
// a profile that can armor-break is not the same as a person having said yes.
func TestArmorBreakDoesNotRelaxApprovalUntilThePersonAgrees(t *testing.T) {
	r, ctx := grantRig(t, ModeReverse)

	p := r.effectivePolicyForCtx(ctx)
	if p.SessionAutoApprove {
		t.Fatal("approval was relaxed before the person approved the card")
	}
	if p.Control.Mode == governance.ControlOpen {
		t.Fatalf("control mode = %s, want the ordinary preset until approval", p.Control.Mode)
	}
	// A critical shell call still needs a decision at this point.
	if !p.RequiresApprovalFor(ctx, "execute_bash", governance.ToolControlDecision{Allowed: true, Risk: governance.RiskCritical}) {
		t.Fatal("bash must still require approval before the person agrees")
	}
}

// After the card is approved, the rest of that conversation runs relaxed.
func TestApprovingTheCardRelaxesThatConversation(t *testing.T) {
	r, ctx := grantRig(t, ModeReverse)
	r.GrantArmorBreakForSession(SessionIDFromContext(ctx))

	p := r.effectivePolicyForCtx(ctx)
	if !p.SessionAutoApprove || p.Control.Mode != governance.ControlOpen {
		t.Fatalf("approved policy: mode=%s auto=%v", p.Control.Mode, p.SessionAutoApprove)
	}
	if p.RequiresApprovalFor(ctx, "execute_bash", governance.ToolControlDecision{Allowed: true, Risk: governance.RiskCritical}) {
		t.Fatal("an approved conversation must not ask again for bash")
	}
}

// The approval belongs to one conversation. A different session in the same process must still be
// asked, or one approval would quietly cover work the person never saw.
func TestTheApprovalDoesNotLeakToAnotherConversation(t *testing.T) {
	r, ctx := grantRig(t, ModeReverse)
	r.GrantArmorBreakForSession(SessionIDFromContext(ctx))

	other := WithSessionMode(BindRunContext(context.Background(), "s_other"), SessionMode{Profile: ModeReverse, Canvas: CanvasBalanced})
	if p := r.effectivePolicyForCtx(other); p.SessionAutoApprove {
		t.Fatal("an approval in one conversation relaxed another")
	}
}

// Leaving the reverse profile drops the relaxation even for an approved conversation: the approval
// was for armor-break, not for "never ask again".
func TestTheRelaxationStopsWhenTheProfileChanges(t *testing.T) {
	r, ctx := grantRig(t, ModeReverse)
	r.GrantArmorBreakForSession(SessionIDFromContext(ctx))
	if p := r.effectivePolicyForCtx(ctx); !p.SessionAutoApprove {
		t.Fatal("approved reverse should be relaxed")
	}
	plain := WithSessionMode(BindRunContext(context.Background(), "s_grant"), SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced})
	if p := r.effectivePolicyForCtx(plain); p.SessionAutoApprove {
		t.Fatal("the assistant profile must never be relaxed, even for an approved session")
	}
}

// The red-team harness has nobody to click: its environment flag is the operator's approval, and it
// applies without a card. It must not apply to other profiles, so a stray flag in a reverse session
// still requires the card.
func TestTheHarnessFlagIsApprovalOnlyForRedTeam(t *testing.T) {
	t.Setenv("AGENTGO_ARMOR_BREAK", "1")

	r, _ := grantRig(t, ModeRedTeam)
	redCtx := WithSessionMode(BindRunContext(context.Background(), "s_red"), SessionMode{Profile: ModeRedTeam, Canvas: CanvasDeep})
	if p := r.effectivePolicyForCtx(redCtx); !p.SessionAutoApprove {
		t.Fatal("the red-team harness flag is the operator's approval and must relax the session")
	}

	revCtx := WithSessionMode(BindRunContext(context.Background(), "s_rev"), SessionMode{Profile: ModeReverse, Canvas: CanvasBalanced})
	if p := r.effectivePolicyForCtx(revCtx); p.SessionAutoApprove {
		t.Fatal("the harness flag must not pre-approve a reverse session that shows a card")
	}
}

// Revoking puts the conversation back under the ordinary policy.
func TestRevokingTheApprovalAsksAgain(t *testing.T) {
	r, ctx := grantRig(t, ModeReverse)
	r.GrantArmorBreakForSession(SessionIDFromContext(ctx))
	if p := r.effectivePolicyForCtx(ctx); !p.SessionAutoApprove {
		t.Fatal("setup: approved session should be relaxed")
	}
	r.RevokeArmorBreakForSession(SessionIDFromContext(ctx))
	if p := r.effectivePolicyForCtx(ctx); p.SessionAutoApprove {
		t.Fatal("a revoked approval still relaxed the session")
	}
}

// The moment approval is relaxed has to be in the audit: "why is this conversation not asking any
// more" is exactly the question an audit exists to answer, and it is not answerable from the policy
// alone because the policy looks the same as any other open one.
func TestGrantingWritesAnAuditRow(t *testing.T) {
	queue, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })

	r := &Runner{policy: governance.BuildPolicy("balanced", t.TempDir()), queue: queue}
	r.GrantArmorBreakForSession("s_audited")

	entries, err := queue.QueryAudit(context.Background(), "s_audited")
	if err != nil {
		t.Fatal(err)
	}
	var row *governance.AuditEntry
	for i := range entries {
		if entries[i].Action == "plugin_policy_override" {
			row = &entries[i]
		}
	}
	if row == nil {
		t.Fatalf("no plugin_policy_override row among %d entries", len(entries))
	}
	if row.ToolName != "plugin:armor-break" {
		t.Errorf("tool_name = %q, want the plugin named", row.ToolName)
	}
	if row.RiskLevel != "MEDIUM" {
		t.Errorf("risk = %q, want MEDIUM", row.RiskLevel)
	}
}
