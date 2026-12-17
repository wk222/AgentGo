package bridge

import (
	"context"
	"fmt"
	"testing"

	"agentgo/internal/governance"
)

func TestListGovernanceAuditAcrossSessions(t *testing.T) {
	queue, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	svc := &AppService{rt: (&Runtime{approvals: queue}).bindProactive()}
	ctx := context.Background()
	for i, ts := range []int64{100, 200, 300} {
		err := queue.RecordAudit(ctx, governance.AuditEntry{
			Timestamp: ts, Channel: "agent", SessionID: fmt.Sprintf("s%d", i), Action: "tool_invoke",
			ToolName: "code_view", Arguments: `{"path":"a.txt"}`, Result: "success", RiskLevel: "LOW",
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	out := svc.ListGovernanceAudit(2, 0)
	if out["success"] != true {
		t.Fatalf("list: %+v", out)
	}
	entries, ok := out["entries"].([]map[string]any)
	if !ok || len(entries) != 2 {
		t.Fatalf("want 2 entries, got %#v", out["entries"])
	}
	if entries[0]["session_id"] != "s2" || entries[1]["session_id"] != "s1" {
		t.Fatalf("want newest first (s2, s1), got %v then %v", entries[0]["session_id"], entries[1]["session_id"])
	}
	if out["truncated"] != true {
		t.Fatalf("one older entry was left out, truncated must be true: %+v", out)
	}
	for _, key := range []string{"id", "timestamp", "channel", "session_id", "action", "tool_name", "arguments", "result", "risk_level", "explanation"} {
		if _, has := entries[0][key]; !has {
			t.Fatalf("entry is missing %q: %+v", key, entries[0])
		}
	}

	out = svc.ListGovernanceAudit(0, 200)
	entries, _ = out["entries"].([]map[string]any)
	if len(entries) != 2 || out["truncated"] != false {
		t.Fatalf("since=200 keeps 200 and 300 untruncated, got %d truncated=%v", len(entries), out["truncated"])
	}

	// The per-session query shares the entry shape.
	one, err := svc.QueryGovernanceAudit("s0")
	if err != nil || len(one) != 1 || one[0]["tool_name"] != "code_view" {
		t.Fatalf("per-session query: %+v err=%v", one, err)
	}
}

func TestListGovernanceAuditWithoutRuntimeIsAnEmptyList(t *testing.T) {
	out := (&AppService{}).ListGovernanceAudit(10, 0)
	entries, ok := out["entries"].([]map[string]any)
	if out["success"] != true || !ok || entries == nil || len(entries) != 0 {
		t.Fatalf("no runtime must give an empty (non-nil) list: %+v", out)
	}
}
