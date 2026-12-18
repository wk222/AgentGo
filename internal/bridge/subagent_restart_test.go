package bridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

// A restart keeps the database and loses memory: the pending runs are still stored (owned by a process that is
// gone), the card, the timer and the conversation lease are not. These tests restart the rig's runtime that way and
// check what the board and the person's answer make of it.

// restart is the process dying and starting again: stored rows now belong to a dead pid, memory is fresh, recovery
// adopts what it can, and the team board is reconciled with what survived.
func (g *memberRig) restart(t *testing.T) (orphaned, kept int) {
	t.Helper()
	ctx := context.Background()
	rows, err := g.s.rt.Sessions().ListPendingRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		r.OwnerPID = deadPID
		if err := g.s.rt.Sessions().SavePendingRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// The old process's timers die with it; here they would outlive the swap and fire into the new memory.
	g.s.rt.subagents.mu.Lock()
	for _, e := range g.s.rt.subagents.entries {
		e.timer.Stop()
	}
	g.s.rt.subagents.mu.Unlock()
	g.s.rt.pending = core.NewDurablePendingStore(g.s.rt.Sessions())
	g.s.rt.subagents = subagentBook{}
	g.s.rt.RecoverPending(ctx)
	return g.s.rt.reconcileMemberPauses(ctx, g.store)
}

// storeCard writes the pause's card into the manager's conversation, as the reply that carried it did.
func (g *memberRig) storeCard(t *testing.T, approvalID string) {
	t.Helper()
	meta := map[string]any{"approval_id": approvalID, "tool_name": "create_tool", "status": "pending"}
	if _, err := g.s.rt.Sessions().AppendMessage(context.Background(), g.parent, "assistant", "「工程师」要给自己造一个工具", "approval", meta); err != nil {
		t.Fatal(err)
	}
}

func (g *memberRig) approvalStatus(t *testing.T, id string) string {
	t.Helper()
	req, err := g.queue.GetRequest(context.Background(), id)
	if err != nil || req == nil {
		t.Fatalf("approval %s: %v %v", id, req, err)
	}
	return req.Status
}

func TestRestartClosesAWaitingHandoffNothingCanAnswerAnyMore(t *testing.T) {
	g := newMemberRig(t)
	lost, lostHandoff := g.pause(t, memberToolArgs)
	live, liveHandoff := g.pause(t, memberToolArgs)
	g.storeCard(t, live)
	// The first one was decided while the process was going down: its approval is settled, so recovery drops its
	// pending run, but the board still says "waiting".
	if err := g.queue.Resolve(context.Background(), lost, false, "x", "tester", &governance.ResumePayload{}); err != nil {
		t.Fatal(err)
	}

	orphaned, kept := g.restart(t)
	if orphaned != 1 || kept != 1 {
		t.Fatalf("orphaned=%d kept=%d, want 1 and 1", orphaned, kept)
	}
	h := g.handoff(t, lostHandoff)
	if h.Status != agent.HandoffFailed || h.Result != orphanedPauseReason {
		t.Errorf("a hand-off nothing can answer must be closed as failed with the reason: %+v", h)
	}
	if h := g.handoff(t, liveHandoff); h.Status != agent.HandoffWaiting {
		t.Errorf("a hand-off whose approval survived must stay waiting: %+v", h)
	}
	if _, ok := g.s.rt.pending.Get(live); !ok {
		t.Error("the surviving approval must be resumable again")
	}
	if st := g.approvalStatus(t, live); st != "pending" {
		t.Errorf("the surviving approval must stay open for the person, it is %q", st)
	}
	if said := g.managerSaid(t); !strings.Contains(said, "重启后这项待批已经丢失") || strings.Count(said, "重启后这项待批已经丢失") != 1 {
		t.Errorf("the manager must be told once about the lost one only:\n%s", said)
	}
	if again, _ := g.s.rt.reconcileMemberPauses(context.Background(), g.store); again != 0 {
		t.Errorf("a second pass must find nothing more to close, closed %d", again)
	}
}

func TestRestartClosesAWaitingHandoffWhosePendingRunIsGone(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.storeCard(t, id)
	if err := g.s.rt.Sessions().DeletePendingRun(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if orphaned, kept := g.restart(t); orphaned != 1 || kept != 0 {
		t.Fatalf("orphaned=%d kept=%d", orphaned, kept)
	}
	if st := g.approvalStatus(t, id); st != "rejected" {
		t.Errorf("a card nothing holds must stop offering a decision: the approval is %q, want rejected", st)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffFailed || h.Result != orphanedPauseReason {
		t.Errorf("%+v", h)
	}
}

func TestRestartThenApproveStillResumesTheMember(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	if orphaned, kept := g.restart(t); orphaned != 0 || kept != 1 {
		t.Fatalf("orphaned=%d kept=%d", orphaned, kept)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffWaiting {
		t.Fatalf("a surviving pause must still be waiting: %+v", h)
	}

	g.s.rt.resumeFn = func(ctx context.Context, pr core.PendingRun, rp *governance.ResumePayload) (*agent.RunResult, error) {
		if pr.SessionID != g.child || pr.HandoffID != hid || rp == nil || !rp.Approved {
			t.Errorf("the member must be resumed in its own conversation with a yes: %+v %+v", pr, rp)
		}
		if _, err := g.reg.InvokeJSON(governance.WithSessionID(ctx, pr.SessionID), "create_tool", pr.Arguments); err != nil {
			return nil, err
		}
		return &agent.RunResult{Content: "tmp_probe_pct 造好了，7/20 = 35.0%", UsedTools: true}, nil
	}
	if out := g.decide(id, true); out["success"] != true || out["resume_error"] != nil {
		t.Fatalf("approve after restart: %+v", out)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffDone || !strings.Contains(h.Result, "35.0%") {
		t.Errorf("the board record must close as done: %+v", h)
	}
	if !g.reg.IsDynamicCompiled("tmp_probe_pct") {
		t.Error("the approved tool was not made")
	}
	if said := g.managerSaid(t); !strings.Contains(said, "35.0%") {
		t.Errorf("the manager must hear the member's report:\n%s", said)
	}
}

// The wait timer is host memory too: without re-arming it a pause that survived a restart would wait for ever.
func TestRestartRearmsTheWaitOfASurvivingPause(t *testing.T) {
	old := agent.SubagentApprovalTTL
	agent.SubagentApprovalTTL = 60 * time.Millisecond
	t.Cleanup(func() { agent.SubagentApprovalTTL = old })

	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.resumeFn = func(context.Context, core.PendingRun, *governance.ResumePayload) (*agent.RunResult, error) {
		t.Error("an expired call must not run")
		return nil, nil
	}
	if _, kept := g.restart(t); kept != 1 {
		t.Fatalf("kept=%d", kept)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, still := g.s.rt.pending.Get(id); !still {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, still := g.s.rt.pending.Get(id); still {
		t.Fatal("a pause that survived the restart must still run out")
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffFailed || !strings.Contains(h.Result, "超时") {
		t.Errorf("%+v", h)
	}
}

// The card is stored with the manager's reply, after the pause is filed. A stop in between leaves a pause that
// survived the restart but that nobody can see; the restart puts its card back, once.
func TestRestartRestoresTheCardOfASurvivingPauseOnce(t *testing.T) {
	g := newMemberRig(t)
	id, _ := g.pause(t, memberToolArgs)
	cardsOf := func() (n int) {
		msgs, err := g.s.rt.Sessions().GetMessages(context.Background(), g.parent, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if m.Type == "approval" && strings.Contains(m.MetaJSON, id) {
				n++
				if !strings.Contains(m.Content, "工程师") || !strings.Contains(m.MetaJSON, "PROBE_KEY") || !strings.Contains(m.MetaJSON, `"status":"pending"`) {
					t.Errorf("the restored card must say whose call it is and carry the whole call: %+v", m)
				}
			}
		}
		return n
	}
	if cardsOf() != 0 {
		t.Fatal("the rig stores no card by itself")
	}
	g.restart(t)
	if cardsOf() != 1 {
		t.Fatalf("a surviving pause with no card must get one, got %d", cardsOf())
	}
	g.restart(t)
	if cardsOf() != 1 {
		t.Fatalf("a card already stored must not be stored again, got %d", cardsOf())
	}
}