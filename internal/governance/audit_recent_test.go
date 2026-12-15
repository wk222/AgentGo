package governance

import (
	"context"
	"fmt"
	"testing"
)

func recordAt(t *testing.T, q *ApprovalQueue, ts int64, session, action string) {
	t.Helper()
	err := q.RecordAudit(context.Background(), AuditEntry{
		Timestamp: ts, Channel: "agent", SessionID: session, Action: action,
		ToolName: "code_view", Result: "success", RiskLevel: "LOW",
	})
	if err != nil {
		t.Fatalf("record audit: %v", err)
	}
}

func TestQueryAuditRecentSpansSessionsNewestFirst(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	recordAt(t, q, 100, "s1", "tool_invoke")
	recordAt(t, q, 300, "s2", "approval_create")
	recordAt(t, q, 200, "s3", "policy_deny")

	got, truncated, err := q.QueryAuditRecent(context.Background(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("three entries under a limit of ten must not be reported as truncated")
	}
	want := []string{"s2", "s3", "s1"}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].SessionID != id {
			t.Fatalf("entry %d is session %s, want %s (newest first)", i, got[i].SessionID, id)
		}
	}
}

func TestQueryAuditRecentSinceAndLimit(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	for i, ts := range []int64{100, 200, 300, 400} {
		recordAt(t, q, ts, fmt.Sprintf("s%d", i), "tool_invoke")
	}
	ctx := context.Background()

	got, truncated, err := q.QueryAuditRecent(ctx, 200, 10)
	if err != nil || truncated || len(got) != 3 {
		t.Fatalf("since=200: got %d entries truncated=%v err=%v, want 3 untruncated", len(got), truncated, err)
	}
	if got[len(got)-1].Timestamp != 200 {
		t.Fatalf("since is inclusive: oldest is %d, want 200", got[len(got)-1].Timestamp)
	}

	got, truncated, err = q.QueryAuditRecent(ctx, 0, 2)
	if err != nil || !truncated || len(got) != 2 {
		t.Fatalf("limit=2: got %d entries truncated=%v err=%v, want 2 truncated", len(got), truncated, err)
	}
	if got[0].Timestamp != 400 || got[1].Timestamp != 300 {
		t.Fatalf("limit keeps the newest: got %d,%d want 400,300", got[0].Timestamp, got[1].Timestamp)
	}

	got, truncated, err = q.QueryAuditRecent(ctx, 0, 4)
	if err != nil || truncated || len(got) != 4 {
		t.Fatalf("limit equal to the count must not look truncated: got %d truncated=%v err=%v", len(got), truncated, err)
	}

	got, _, err = q.QueryAuditRecent(ctx, 1000, 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("nothing is newer than 1000: got %d err=%v", len(got), err)
	}
}

func TestQueryAuditRecentSameSecondKeepsInsertionOrder(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	recordAt(t, q, 500, "first", "approval_create")
	recordAt(t, q, 500, "second", "approval_approve")

	got, _, err := q.QueryAuditRecent(context.Background(), 0, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d entries err=%v", len(got), err)
	}
	if got[0].SessionID != "second" {
		t.Fatalf("within one second the later record comes first, got %s", got[0].SessionID)
	}
}

func TestQueryAuditRecentLimitIsCapped(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	for i := 0; i < maxAuditRecent+5; i++ {
		recordAt(t, q, int64(1000+i), "s", "tool_invoke")
	}
	got, truncated, err := q.QueryAuditRecent(context.Background(), 0, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxAuditRecent || !truncated {
		t.Fatalf("a huge limit is capped: got %d truncated=%v, want %d truncated", len(got), truncated, maxAuditRecent)
	}
	got, truncated, err = q.QueryAuditRecent(context.Background(), 0, 0)
	if err != nil || len(got) != defaultAuditRecent || !truncated {
		t.Fatalf("no limit means the default: got %d truncated=%v err=%v", len(got), truncated, err)
	}
}

func TestQueryAuditRecentWithoutQueueIsEmpty(t *testing.T) {
	var q *ApprovalQueue
	got, truncated, err := q.QueryAuditRecent(context.Background(), 0, 10)
	if err != nil || truncated || len(got) != 0 {
		t.Fatalf("nil queue: got %d truncated=%v err=%v", len(got), truncated, err)
	}
}
