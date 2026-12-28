package teamledger

import (
	"context"
	"testing"
)

func open(t *testing.T) *Ledger {
	t.Helper()
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func TestIssueUpsertAccumulatesHistory(t *testing.T) {
	l := open(t)
	ctx := context.Background()
	key, err := l.UpsertIssue(ctx, "", "支付服务", "错误率", "3.2%", "open", "")
	if err != nil {
		t.Fatal(err)
	}
	// Same subject+aspect — same row, not a new one.
	key2, err := l.UpsertIssue(ctx, "", "支付服务", "错误率", "1.1%", "improved", "")
	if err != nil {
		t.Fatal(err)
	}
	if key != key2 {
		t.Fatalf("same subject+aspect must map to one row: %q vs %q", key, key2)
	}
	rows, err := l.ListIssues(ctx, "", false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("want 1 row, got %v %+v", err, rows)
	}
	if rows[0].Value != "1.1%" || rows[0].Status != "improved" {
		t.Fatalf("update must overwrite value/status: %+v", rows[0])
	}
	if rows[0].FirstAt == "" || rows[0].LastAt == "" {
		t.Fatal("timestamps must be recorded")
	}
}

func TestListExcludesClosedUnlessAsked(t *testing.T) {
	l := open(t)
	ctx := context.Background()
	_, _ = l.UpsertIssue(ctx, "", "a", "b", "v", "closed", "")
	rows, _ := l.ListIssues(ctx, "", false)
	if len(rows) != 0 {
		t.Fatal("closed rows are not attention items")
	}
	rows, _ = l.ListIssues(ctx, "", true)
	if len(rows) != 1 {
		t.Fatal("all=true must include closed")
	}
}

func TestInvalidStatusRejected(t *testing.T) {
	l := open(t)
	if _, err := l.UpsertIssue(context.Background(), "", "a", "b", "v", "whatever", ""); err == nil {
		t.Fatal("invented statuses must be rejected")
	}
}

func TestScopesDoNotLeak(t *testing.T) {
	l := open(t)
	ctx := context.Background()
	_, _ = l.UpsertIssue(ctx, "project-a", "x", "y", "v", "open", "")
	rows, _ := l.ListIssues(ctx, "project-b", false)
	if len(rows) != 0 {
		t.Fatal("projects never see each other's issues")
	}
	rows, _ = l.ListIssues(ctx, "", false)
	if len(rows) != 0 {
		t.Fatal("the unscoped book is separate too")
	}
}

func TestCommitEntryRoundtrip(t *testing.T) {
	l := open(t)
	ctx := context.Background()
	if err := l.CommitEntry(ctx, "", "channel_send", "feishu-alerts", "cref:x:abc", "通报已发"); err != nil {
		t.Fatal(err)
	}
	rows, err := l.Entries(ctx, "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("want 1 entry: %v", err)
	}
	if rows[0].Ref != "cref:x:abc" || rows[0].Source != "feishu-alerts" {
		t.Fatalf("provenance must roundtrip: %+v", rows[0])
	}
}

func TestSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	l, _ := Open(dir)
	_, _ = l.UpsertIssue(context.Background(), "", "a", "b", "v", "open", "")
	l.Close()
	l2, _ := Open(dir)
	defer l2.Close()
	rows, _ := l2.ListIssues(context.Background(), "", false)
	if len(rows) != 1 {
		t.Fatal("the ledger is durable across restarts")
	}
}
