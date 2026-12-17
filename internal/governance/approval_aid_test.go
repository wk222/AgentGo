package governance

import (
	"context"
	"strings"
	"testing"
)

func aidMiddleware(t *testing.T) (*GovernanceMiddleware, *ApprovalQueue) {
	t.Helper()
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return NewGovernanceMiddleware(q, Policy{WorkspaceRoot: t.TempDir(), ToolRiskLevels: map[string]RiskLevel{"aid_tool": RiskHigh}}), q
}

func TestApprovalAidNoteIsShownToThePersonWhoApproves(t *testing.T) {
	defer RegisterApprovalAid("aid_tool", ApprovalAid{Note: func(args string) string {
		return "Provider: relay.example, model: dall-e-3, size: 1024x1024"
	}})()
	mw, q := aidMiddleware(t)
	ctx := WithCallID(WithSessionID(context.Background(), "s-aid"), "call-aid")
	ran := false
	_, _ = mw.InvokeWithPolicy(ctx, "aid_tool", `{"prompt":"a cat"}`, func(context.Context, string) (string, error) {
		ran = true
		return "done", nil
	})
	if ran {
		t.Fatal("the call ran before anybody approved it")
	}
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("want one pending approval: %v %#v", err, pending)
	}
	if !strings.Contains(pending[0].Prompt, "Provider: relay.example, model: dall-e-3") {
		t.Errorf("the approval prompt lacks the note: %q", pending[0].Prompt)
	}
	if note, _ := pending[0].Metadata["approval_note"].(string); !strings.Contains(note, "dall-e-3") {
		t.Errorf("approval metadata lacks the note: %#v", pending[0].Metadata)
	}
}

func TestApprovalAidWaiveSkipsTheQuestionAndIsAudited(t *testing.T) {
	free := true
	defer RegisterApprovalAid("aid_tool", ApprovalAid{Waive: func(context.Context, string) (bool, string) {
		return free, "already on disk"
	}})()
	mw, q := aidMiddleware(t)
	ctx := WithCallID(WithSessionID(context.Background(), "s-waive"), "call-waive")
	runs := 0
	call := func() (string, error) {
		return mw.InvokeWithPolicy(ctx, "aid_tool", `{"prompt":"a cat"}`, func(context.Context, string) (string, error) {
			runs++
			return "done", nil
		})
	}
	if out, err := call(); err != nil || out != "done" || runs != 1 {
		t.Fatalf("a free call should run without approval: out=%q err=%v runs=%d", out, err, runs)
	}
	audit, err := q.QueryAudit(ctx, "s-waive")
	if err != nil {
		t.Fatal(err)
	}
	waived := false
	for _, row := range audit {
		if row.Action == "approval_waived" && strings.Contains(row.Explanation, "already on disk") {
			waived = true
		}
	}
	if !waived {
		t.Errorf("the waiver is not in the audit trail: %#v", audit)
	}

	free = false
	runs = 0
	_, _ = call()
	if runs != 0 {
		t.Error("a call that is not free must wait for approval")
	}
	if pending, _ := q.ListPending(ctx, nil); len(pending) != 1 {
		t.Errorf("want one pending approval once the waiver says no, got %d", len(pending))
	}
}

func TestApprovalAidDisposeWithdrawsOnlyItsOwnRegistration(t *testing.T) {
	first := RegisterApprovalAid("aid_swap", ApprovalAid{Note: func(string) string { return "first" }})
	second := RegisterApprovalAid("aid_swap", ApprovalAid{Note: func(string) string { return "second" }})
	first() // the earlier owner leaves: the newer registration stays
	if a, ok := approvalAidOf("aid_swap"); !ok || a.Note("") != "second" {
		t.Fatal("a stale dispose removed the newer registration")
	}
	second()
	if _, ok := approvalAidOf("aid_swap"); ok {
		t.Fatal("dispose did not withdraw the aid")
	}
}
