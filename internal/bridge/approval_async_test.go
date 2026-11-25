package bridge

import (
	"context"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/core"
)

// Approving used to block the binding until the resumed turn finished, so the
// desktop held a call open with a 16-minute timeout. The decision and the work are
// now separate: the click returns as soon as the decision is recorded, and the
// work reports itself through the events a turn already emits.
func TestAsyncApprovalReturnsBeforeTheResumeFinishes(t *testing.T) {
	g := newResumeRig(t)
	id := g.pause(t, "code_edit")
	g.startRun(t, "run_async")

	release := make(chan struct{})
	g.script = func(ctx context.Context, n int, pr core.PendingRun) (*agent.RunResult, error) {
		<-release // hold the resumed run open
		return &agent.RunResult{Content: "done"}, nil
	}

	started := time.Now()
	out := g.s.ResolveApprovalAsync(id, true, "", "")
	elapsed := time.Since(started)

	if out["success"] == false {
		t.Fatalf("decision should be recorded: %+v", out)
	}
	if out["accepted"] != true {
		t.Errorf("a recorded approval should report accepted: %+v", out)
	}
	// The resumed run is still blocked on release, so returning at all proves the
	// call did not wait for it.
	if elapsed > 2*time.Second {
		t.Fatalf("ResolveApprovalAsync took %v; it must not wait for the resumed run", elapsed)
	}

	close(release)
	// The resume runs in a goroutine now, so the test waits for it the only way a
	// test can: a bounded poll on the counter the rig already keeps.
	deadline := time.Now().Add(5 * time.Second)
	for g.calls.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := g.calls.Load(); got != 1 {
		t.Fatalf("the resumed run should have run once, got %d", got)
	}
}

// An unknown approval is refused before anything is started.
func TestAsyncApprovalRefusesAnUnknownID(t *testing.T) {
	g := newResumeRig(t)
	out := g.s.ResolveApprovalAsync("no-such-approval", true, "", "")
	if out["success"] != false {
		t.Fatalf("an unknown approval must be refused: %+v", out)
	}
	if out["accepted"] == true {
		t.Errorf("a refused decision must not report accepted: %+v", out)
	}
}

// A refusal (deny) settles the request and never starts a resume.
func TestAsyncDenyRecordsTheDecisionWithoutResuming(t *testing.T) {
	g := newResumeRig(t)
	id := g.pause(t, "execute_bash")
	g.startRun(t, "run_deny")

	out := g.s.ResolveApprovalAsync(id, false, "not this time", "")
	if out["success"] == false {
		t.Fatalf("a refusal should be recorded: %+v", out)
	}
	if g.calls.Load() != 0 {
		t.Errorf("a denied approval must not resume the run, got %d calls", g.calls.Load())
	}
}

// The empty id is caught before the flow, so a missing argument reads as a usage
// error rather than "approval not found".
func TestAsyncApprovalNeedsAnID(t *testing.T) {
	g := newResumeRig(t)
	out := g.s.ResolveApprovalAsync("   ", true, "", "")
	if out["success"] != false {
		t.Fatalf("an empty id must be refused: %+v", out)
	}
}
