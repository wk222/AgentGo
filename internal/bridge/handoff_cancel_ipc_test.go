package bridge

import (
	"context"
	"strings"
	"testing"

	"agentgo/internal/agent"
)

func TestCancelAWaitingTaskRefusesItsPauseAndTellsTheManager(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.storeCard(t, id)

	got := g.s.CancelHandoff(hid)
	if got["success"] != true || got["state"] != "waiting" {
		t.Fatalf("cancel of a waiting task: %v", got)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffCanceled || h.Result != canceledOnBoardResult {
		t.Errorf("the board must say canceled by the person: %+v", h)
	}
	if _, ok := g.s.rt.pending.Get(id); ok {
		t.Error("the pause must no longer be answerable")
	}
	if st := g.approvalStatus(t, id); st != "rejected" {
		t.Errorf("the card must stop offering a decision, the approval is %q", st)
	}
	if g.released.Load() != 1 {
		t.Errorf("the member's conversation must be freed once, released %d times", g.released.Load())
	}
	if said := g.managerSaid(t); !strings.Contains(said, "你取消了「工程师」的任务") {
		t.Errorf("the manager must be told:\n%s", said)
	}
	if again := g.s.CancelHandoff(hid); again["success"] == true {
		t.Errorf("a finished task cannot be canceled again: %v", again)
	}
}

func TestCancelARunningTaskEndsItsRunAndLeavesTheRecordToItsOwner(t *testing.T) {
	g := newMemberRig(t)
	ctx, untrack := agent.TrackMemberRun(context.Background(), "ho_running")
	defer untrack()

	got := g.s.CancelHandoff("ho_running")
	if got["success"] != true || got["state"] != "running" {
		t.Fatalf("cancel of a running task: %v", got)
	}
	if !agent.MemberRunCanceled(ctx) {
		t.Error("the run must have been ended as stopped by the person")
	}
}

func TestCancelATaskNothingHoldsClosesItsRecordAndRefusesUnknownOnes(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	if err := g.s.rt.Sessions().DeletePendingRun(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	g.s.rt.pending.Take(id)

	if got := g.s.CancelHandoff(hid); got["success"] != true || got["state"] != "stale" {
		t.Fatalf("a record nothing holds is closed: %v", got)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffCanceled {
		t.Errorf("%+v", h)
	}
	if got := g.s.CancelHandoff("ho_nope"); got["success"] == true {
		t.Errorf("an unknown task cannot be canceled: %v", got)
	}
	if got := g.s.CancelHandoff(""); got["success"] == true {
		t.Errorf("an empty id cannot be canceled: %v", got)
	}
}
