package agent

import (
	"testing"
	"time"
)

func TestRunControlRunningListsSessionsOldestFirst(t *testing.T) {
	rc := NewRunControl()
	if got := rc.Running(); len(got) != 0 {
		t.Fatalf("idle control lists %+v", got)
	}

	b := rc.Begin("agentic:b") // the prefix does not make it a different session
	defer b.End()
	time.Sleep(5 * time.Millisecond)
	a := rc.Begin("a")
	defer a.End()
	again := rc.Begin("b") // a second run must not restart the session's clock
	defer again.End()

	got := rc.Running()
	if len(got) != 2 || got[0].SessionID != "b" || got[1].SessionID != "a" {
		t.Fatalf("running = %+v, want b then a", got)
	}
	if got[0].StartedAt.IsZero() || !got[0].StartedAt.Before(got[1].StartedAt) {
		t.Fatalf("start times = %v, %v", got[0].StartedAt, got[1].StartedAt)
	}
}

func TestRunControlRunningForgetsEndedRuns(t *testing.T) {
	rc := NewRunControl()
	a := rc.Begin("a")
	b := rc.Begin("b")
	a.End()
	if got := rc.Running(); len(got) != 1 || got[0].SessionID != "b" {
		t.Fatalf("running = %+v", got)
	}

	// A new run of the same session starts a new clock.
	first := rc.Running()[0].StartedAt
	b.End()
	time.Sleep(5 * time.Millisecond)
	restarted := rc.Begin("b")
	defer restarted.End()
	if again := rc.Running()[0].StartedAt; !again.After(first) {
		t.Fatalf("restarted run kept the old start: %v then %v", first, again)
	}
}

func TestRunControlRunningIsSafeWithoutAControl(t *testing.T) {
	var rc *RunControl
	if got := rc.Running(); got != nil {
		t.Fatalf("nil control lists %+v", got)
	}
	var r *Runner
	if got := r.RunningSessions(); got != nil {
		t.Fatalf("nil runner lists %+v", got)
	}
	// A runner with no control still gets a usable (nil) handle.
	r = &Runner{}
	if h := r.beginRunControl("chat"); h != nil {
		t.Fatalf("handle without control = %+v", h)
	}
}
