package agent

import (
	"context"
	"testing"
)

func TestRunControl_SteerInbox(t *testing.T) {
	rc := NewRunControl()
	sid := "test-session-123"

	// 1. Not running: AddSteer should return false
	if rc.IsRunning(sid) {
		t.Fatal("session should not be running initially")
	}
	if rc.AddSteer(sid, "steer 1") {
		t.Fatal("AddSteer should fail when session is not running")
	}

	// 2. Start running via context cancel
	ctx, cancel := context.WithCancel(context.Background())
	_ = ctx
	defer cancel()
	run := rc.Begin(sid)
	run.SetCtxCancel(cancel)

	if !rc.IsRunning(sid) {
		t.Fatal("session should be reported as running")
	}

	// 3. Queue steers
	if !rc.AddSteer(sid, "focus on handlers.go") {
		t.Fatal("AddSteer should succeed when session is running")
	}
	if !rc.AddSteer(sid, "also add error handling") {
		t.Fatal("second AddSteer should succeed")
	}

	// 4. Drain steers
	steers := rc.DrainSteers(sid)
	if len(steers) != 2 {
		t.Fatalf("expected 2 steers, got %d", len(steers))
	}
	if steers[0] != "focus on handlers.go" || steers[1] != "also add error handling" {
		t.Fatalf("unexpected steer content: %+v", steers)
	}

	// 5. Subsequent drain should be empty
	if drainedAgain := rc.DrainSteers(sid); len(drainedAgain) != 0 {
		t.Fatalf("subsequent drain should be empty, got %+v", drainedAgain)
	}

	// 6. Clear session
	run.End()
	if rc.IsRunning(sid) {
		t.Fatal("session should not be running after clear")
	}
}

// A session can carry two live executions (a resumed leg while the next turn
// starts). Ending one must leave the other registered and stoppable.
func TestRunControlKeepsEveryRunOfOneSession(t *testing.T) {
	rc := NewRunControl()
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()

	first := rc.Begin("chat")
	first.SetCtxCancel(cancelA)
	second := rc.Begin("agentic:chat")
	second.SetCtxCancel(cancelB)

	first.End()
	if !rc.IsRunning("chat") || rc.Active() != 1 {
		t.Fatal("the first leg ending unregistered the second run")
	}
	if !rc.AddSteer("chat", "keep going") {
		t.Fatal("the second run must still accept steers")
	}

	if !rc.CancelSession("chat") {
		t.Fatal("stop did not reach the remaining run")
	}
	if ctxB.Err() == nil {
		t.Fatal("stop did not cancel the remaining run")
	}
	if ctxA.Err() != nil {
		t.Fatal("stop reached a run that had already ended")
	}

	second.End()
	if rc.IsRunning("chat") || rc.Active() != 0 {
		t.Fatal("completed run left stale handles")
	}
}

// Stopping a session cancels every execution, not only the one that registered last.
func TestRunControlCancelSessionStopsEveryRun(t *testing.T) {
	rc := NewRunControl()
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()

	a := rc.Begin("chat")
	a.SetCtxCancel(cancelA)
	b := rc.Begin("chat")
	b.SetCtxCancel(cancelB)
	defer a.End()
	defer b.End()

	if !rc.CancelSession("chat") {
		t.Fatal("CancelSession reported nothing to stop")
	}
	if ctxA.Err() == nil || ctxB.Err() == nil {
		t.Fatalf("one run survived the stop: a=%v b=%v", ctxA.Err(), ctxB.Err())
	}
}

func TestRunControlUsesSameKeyForDesktopAndAgenticRuns(t *testing.T) {
	rc := NewRunControl()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := rc.Begin("agentic:chat")
	run.SetCtxCancel(cancel)
	if !rc.IsRunning("chat") || !rc.AddSteer("chat", "new instruction") {
		t.Fatal("transport prefix hid the active run")
	}
	if got := rc.DrainSteers("agentic:chat"); len(got) != 1 {
		t.Fatal(got)
	}
	if !rc.CancelSession("chat") || ctx.Err() != context.Canceled {
		t.Fatal("stop did not reach active run")
	}
	run.End()
	if rc.IsRunning("chat") || rc.Active() != 0 {
		t.Fatal("completed run left stale handles")
	}
}
