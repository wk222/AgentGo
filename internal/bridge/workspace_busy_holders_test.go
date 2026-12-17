package bridge

import (
	"strings"
	"testing"

	"agentgo/internal/core"
)

// The busy message must name who is holding the workspace: "2 run(s) in progress"
// leaves the person with nothing to click, while the session ids can be jumped to.
func TestBusyHoldersNameTheSessions(t *testing.T) {
	pending := core.NewPendingStore()
	pending.Set(core.PendingRun{ApprovalID: "a1", SessionID: "sess-a", ToolName: "execute_bash"})
	pending.Set(core.PendingRun{ApprovalID: "a2", SessionID: "sess-b", ToolName: "execute_bash"})
	// A second request from the same conversation is still one holder.
	pending.Set(core.PendingRun{ApprovalID: "a3", SessionID: "sess-a", ToolName: "execute_bash"})

	rt := (&Runtime{pending: pending}).bindProactive()
	holders := rt.WorkspaceBusyHolders()
	if len(holders.Waiting) != 2 || holders.Waiting[0] != "sess-a" || holders.Waiting[1] != "sess-b" {
		t.Fatalf("waiting holders = %v, want sess-a and sess-b once each", holders.Waiting)
	}
	reason := rt.workspaceBusyReason()
	if !strings.Contains(reason, "3 request(s)") {
		t.Errorf("reason should still count requests: %q", reason)
	}
	for _, want := range []string{"sess-a", "sess-b"} {
		if !strings.Contains(reason, want) {
			t.Errorf("reason %q should name %s", reason, want)
		}
	}
}

// A long holder list is cut, so the message stays one line the UI can show.
func TestBusyHoldersAreCapped(t *testing.T) {
	got := holderSuffix([]string{"a", "b", "c", "d", "e"})
	if !strings.Contains(got, "a, b, c") || !strings.Contains(got, "2 more") {
		t.Fatalf("holderSuffix = %q, want the first three and a count of the rest", got)
	}
	if got := holderSuffix(nil); got != "" {
		t.Fatalf("no holders should add nothing, got %q", got)
	}
}

// An idle runtime names nobody and still reports the workspace as free.
func TestIdleWorkspaceHasNoHolders(t *testing.T) {
	rt := (&Runtime{pending: core.NewPendingStore()}).bindProactive()
	if reason := rt.workspaceBusyReason(); reason != "" {
		t.Fatalf("idle runtime should not be busy, got %q", reason)
	}
	h := rt.WorkspaceBusyHolders()
	if len(h.Running) != 0 || len(h.Waiting) != 0 {
		t.Fatalf("idle holders = %+v", h)
	}
}
