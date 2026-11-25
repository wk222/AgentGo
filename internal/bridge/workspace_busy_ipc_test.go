package bridge

import (
	"strings"
	"testing"

	"agentgo/internal/core"
)

// A refused workspace switch must tell the person WHICH conversation is holding it.
// Titles are what they can recognise; the ids stay available for a jump.
func TestRefusedSwitchNamesTheHoldingConversations(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	created := svc.NewSession("重构支付模块")
	if created["success"] != true {
		t.Fatalf("create session: %+v", created)
	}
	sessionA, _ := created["id"].(string)
	if sessionA == "" {
		t.Fatal("session id missing")
	}

	// A pending approval from that conversation holds the workspace.
	rt.pending.Set(core.PendingRun{
		ApprovalID: "ap1", SessionID: sessionA, ToolName: "execute_bash", Arguments: "{}",
	})

	out := svc.SetWorkspaceRoot(t.TempDir())
	if out["success"] != false {
		t.Fatalf("switch should have been refused: %+v", out)
	}
	if out["busy"] != true {
		t.Fatalf("refusal should be marked busy: %+v", out)
	}
	msg, _ := out["error"].(string)
	if !strings.Contains(msg, "重构支付模块") {
		t.Errorf("error %q should name the conversation title", msg)
	}
	if waiting, ok := out["waiting"].([]string); !ok || len(waiting) != 1 || waiting[0] != sessionA {
		t.Errorf("waiting holders = %v, want [%s]", out["waiting"], sessionA)
	}
}

// An idle runtime can switch: the same call returns success and no busy fields.
func TestSwitchSucceedsWhenNothingIsHoldingTheWorkspace(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	out := svc.SetWorkspaceRoot(t.TempDir())
	if out["success"] != true {
		t.Fatalf("idle workspace should switch: %+v", out)
	}
	if _, busy := out["busy"]; busy {
		t.Errorf("a successful switch must not carry busy fields: %+v", out)
	}
}
