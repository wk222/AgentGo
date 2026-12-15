package governance

import (
	"context"
	"testing"
)

// Deleting one conversation must not leave a decision waiting for it, and must
// not touch the approvals of any other conversation.
func TestExpirePendingForSessionOnlyTouchesThatConversation(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	ctx := context.Background()

	seed := func(id, sessionID string) {
		req := NewApprovalRequest(string(KindToolApproval), "workspace_write", "write "+id, "may I?")
		req.ID = id
		req.Metadata["session_id"] = sessionID
		if err := q.CreateRequest(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	seed("ap-doomed", "s-doomed")
	seed("ap-kept", "s-kept")

	n, err := q.ExpirePendingForSession(ctx, "s-doomed")
	if err != nil || n != 1 {
		t.Fatalf("expired=%d err=%v, want 1", n, err)
	}
	doomed, err := q.GetRequest(ctx, "ap-doomed")
	if err != nil || doomed == nil || doomed.Status == "pending" {
		t.Fatalf("the deleted conversation still waits for a decision: %+v err=%v", doomed, err)
	}
	kept, err := q.GetRequest(ctx, "ap-kept")
	if err != nil || kept == nil || kept.Status != "pending" {
		t.Fatalf("another conversation's approval was touched: %+v err=%v", kept, err)
	}
	if n, err := q.ExpirePendingForSession(ctx, ""); err != nil || n != 0 {
		t.Fatalf("an empty session must expire nothing: n=%d err=%v", n, err)
	}
}
