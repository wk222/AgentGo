package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

func TestNoPromptRefusesWhatWouldAskAndCreatesNoApproval(t *testing.T) {
	queue, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	mw := NewGovernanceMiddleware(queue, Policy{MaxDailyBudget: 100, ToolRiskLevels: map[string]RiskLevel{"mcp_filesystem": RiskHigh}})
	runs := 0
	w, err := mw.WrapInvokableToolCall(context.Background(), func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		runs++
		return "ran", nil
	}, &adk.ToolContext{Name: "mcp_filesystem"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithNoPrompt(WithSessionID(context.Background(), "sess-N"))
	if _, err := w(ctx, `{"path":"/a"}`); !errors.Is(err, ErrNeedsApproval) || runs != 0 {
		t.Fatalf("a call that needs approval must be refused (err=%v runs=%d)", err, runs)
	}
	// Refusing is not pausing: nothing was queued for the person to answer.
	if pending, err := queue.ListPending(context.Background(), nil); err != nil || len(pending) != 0 {
		t.Fatalf("pending approvals = %d (err=%v), want none", len(pending), err)
	}
}

func TestNoPromptStillHonoursRememberedApproval(t *testing.T) {
	wrapped, runs := rememberedHarness(t, RiskHigh, "mcp_filesystem")
	ctx := WithNoPrompt(WithSessionID(context.Background(), "sess-M"))
	t.Cleanup(func() { ForgetRemembered("sess-M") })
	if err := RememberApproval("sess-M", "mcp_filesystem", "", ScopeTool); err != nil {
		t.Fatal(err)
	}
	if out, err := wrapped(ctx, `{"path":"/a"}`); err != nil || out != "ran" || *runs != 1 {
		t.Fatalf("a remembered tool should run inside a script (out=%q err=%v runs=%d)", out, err, *runs)
	}
}

// Under a policy that does not ask for a call (the "open" preset), a script's call runs as usual: refusal is only for
// calls that would have asked.
func TestNoPromptLetsCallsThatNeedNoApprovalRun(t *testing.T) {
	queue, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	mw := NewGovernanceMiddleware(queue, BuildPolicy(string(ControlOpen), ""))
	runs := 0
	w, err := mw.WrapInvokableToolCall(context.Background(), func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		runs++
		return "ran", nil
	}, &adk.ToolContext{Name: "read_workspace_file"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithNoPrompt(WithSessionID(context.Background(), "sess-L"))
	if out, err := w(ctx, `{"path":"a.txt"}`); err != nil || out != "ran" || runs != 1 {
		t.Fatalf("out=%q err=%v runs=%d", out, err, runs)
	}
	// ...but the shell still asks under that preset, so a script cannot reach it.
	mwShell, _ := mw.WrapInvokableToolCall(context.Background(), func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		runs++
		return "ran", nil
	}, &adk.ToolContext{Name: "execute_bash"})
	if _, err := mwShell(ctx, `{"command":"dir"}`); !errors.Is(err, ErrNeedsApproval) || runs != 1 {
		t.Fatalf("execute_bash must stay approval-gated inside a script (err=%v runs=%d)", err, runs)
	}
}
