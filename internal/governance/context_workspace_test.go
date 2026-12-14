package governance

import (
	"context"
	"testing"
)

func TestRunScopedWorkspaceOverridesThePolicyForPathDecisions(t *testing.T) {
	mw := NewGovernanceMiddleware(nil, BuildPolicy("balanced", `D:\active`))

	if got := mw.workspaceRoot(context.Background()); got != `D:\active` {
		t.Fatalf("default root = %q", got)
	}

	ctx := WithWorkspaceRoot(context.Background(), `E:\project`)
	if got := mw.workspaceRoot(ctx); got != `E:\project` {
		t.Fatalf("run root = %q", got)
	}
	p := mw.policyForCall(ctx)
	if p.WorkspaceRoot != `E:\project` {
		t.Fatalf("policy for the call carries %q", p.WorkspaceRoot)
	}
	// The middleware's own policy must stay untouched: two runs for different
	// projects share it, and mutating it would make them race.
	if mw.policy.WorkspaceRoot != `D:\active` {
		t.Fatalf("the shared policy was mutated to %q", mw.policy.WorkspaceRoot)
	}

	if root, ok := WorkspaceRootFromContext(WithWorkspaceRoot(ctx, "  ")); !ok || root != `E:\project` {
		t.Fatalf("an empty override must leave the existing scope in place, got %q/%v", root, ok)
	}
}

// An approval granted in workspace A cannot be consumed by a run scoped to B,
// even when the middleware was built for A: the run scope takes precedence.
func TestAnApprovalCannotBeConsumedUnderAnotherRunWorkspace(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	ctx := WithCallID(WithSessionID(context.Background(), "a"), "call-a")
	approvedInvocation(t, q, ctx, "workspace-a")

	mw := NewGovernanceMiddleware(q, Policy{WorkspaceRoot: "workspace-a", ToolRiskLevels: map[string]RiskLevel{"create_tool": RiskHigh}})
	ran := false
	scoped := WithWorkspaceRoot(ctx, "workspace-b")
	_, _ = mw.InvokeWithPolicy(scoped, "create_tool", `{"name":"demo"}`, func(context.Context, string) (string, error) {
		ran = true
		return "done", nil
	})
	if ran {
		t.Fatal("an approval for workspace-a was consumed by a run in workspace-b")
	}
}
