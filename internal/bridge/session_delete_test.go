package bridge

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"agentgo/internal/checkpoint"
	"agentgo/internal/core"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
)

// deleteRunEngine holds a turn open until it is cancelled, like a long model run,
// and reports when it has actually left.
type deleteRunEngine struct{ entered, exited chan struct{} }

func (deleteRunEngine) ID() string { return "delete-run" }

func (e deleteRunEngine) Run(ctx context.Context, _ engine.RunRequest, _ engine.Emitter) (engine.RunResult, error) {
	e.entered <- struct{}{}
	<-ctx.Done()
	e.exited <- struct{}{}
	return engine.RunResult{Messages: []engine.Message{{Role: "assistant", Type: "text", Content: "late answer"}}}, nil
}

func waitSignal(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal(what)
	}
}

// Deleting a conversation stops its turn: otherwise the run keeps working for
// the rest of its timeout and everything it produces lands nowhere. Nothing the
// conversation left behind may survive it either: a pause waiting for a decision,
// a checkpoint it could resume, a background task it started.
func TestDeleteSessionStopsItsRunningTurn(t *testing.T) {
	eng := deleteRunEngine{entered: make(chan struct{}, 1), exited: make(chan struct{}, 1)}
	s, sid := newLoggedService(t, eng)
	seeded := seedSessionLeftovers(t, s, sid)

	if out := s.RunEngine("delete-run", sid, "slow", nil); out["success"] != true {
		t.Fatalf("run: %v", out)
	}
	waitSignal(t, eng.entered, "the run never started")

	out := s.DeleteSession(sid)
	if out["success"] != true || out["cancelled"] != true || out["stopped"] != true {
		t.Fatalf("delete must report a confirmed stop: %v", out)
	}
	waitSignal(t, eng.exited, "the run outlived the session it belonged to")

	ctx := context.Background()
	if msgs, err := s.rt.Sessions().GetMessages(ctx, sid, 10); err != nil || len(msgs) != 0 {
		t.Fatalf("transcript after delete = %+v err=%v", msgs, err)
	}
	if list, err := s.rt.Sessions().List(ctx, 10); err != nil || len(list) != 0 {
		t.Fatalf("session survived: %+v err=%v", list, err)
	}
	seeded.assertGone(t, ctx)
}

// leftovers are what a conversation owns outside its own rows.
type leftovers struct {
	service *AppService
	cpID    string
	pending string
	approve string
}

func seedSessionLeftovers(t *testing.T, s *AppService, sid string) leftovers {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "leftovers.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	cp, err := checkpoint.OpenSQLiteStore(db)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	s.rt.cpStore = cp
	s.rt.approvals = queue
	s.rt.pending = core.NewPendingStore()

	cpID := checkpoint.CheckpointIDForSession(sid)
	if err := cp.Set(ctx, cpID, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	s.rt.pending.Set(core.PendingRun{SessionID: sid, ApprovalID: "ap-pending", UserText: "wait"})
	req := governance.NewApprovalRequest(string(governance.KindToolApproval), "workspace_write", "write a file", "may I?")
	req.ID = "ap-approval"
	req.Metadata["session_id"] = sid
	if err := queue.CreateRequest(ctx, req); err != nil {
		t.Fatal(err)
	}
	return leftovers{service: s, cpID: cpID, pending: "ap-pending", approve: "ap-approval"}
}

func (l leftovers) assertGone(t *testing.T, ctx context.Context) {
	t.Helper()
	if _, ok, err := l.service.rt.cpStore.Get(ctx, l.cpID); err != nil || ok {
		t.Fatalf("checkpoint survived the delete: found=%v err=%v", ok, err)
	}
	if _, ok := l.service.rt.pending.Get(l.pending); ok {
		t.Fatal("a pause for the deleted conversation is still waiting")
	}
	req, err := l.service.rt.approvals.GetRequest(ctx, l.approve)
	if err != nil {
		t.Fatal(err)
	}
	if req != nil && req.Status == "pending" {
		t.Fatalf("an approval for the deleted conversation is still pending: %+v", req)
	}
}

// A run that ignores the stop signal must not be reported as stopped: the two
// facts are different, and only one of them means no more output is coming.
func TestDeleteSessionReportsAnUnconfirmedStop(t *testing.T) {
	old := sessionStopWait
	sessionStopWait = 50 * time.Millisecond
	t.Cleanup(func() { sessionStopWait = old })

	eng := &stubbornRunEngine{entered: make(chan struct{}, 1), release: make(chan struct{}), exited: make(chan struct{}, 1)}
	s, sid := newLoggedService(t, eng)
	if out := s.RunEngine("stubborn", sid, "slow", nil); out["success"] != true {
		t.Fatalf("run: %v", out)
	}
	waitSignal(t, eng.entered, "the run never started")

	out := s.DeleteSession(sid)
	if out["success"] != true || out["cancelled"] != true || out["stopped"] != false {
		t.Fatalf("delete must admit the run has not left yet: %v", out)
	}
	if list, err := s.rt.Sessions().List(context.Background(), 10); err != nil || len(list) != 0 {
		t.Fatalf("session rows must still go: %+v err=%v", list, err)
	}

	close(eng.release)
	waitSignal(t, eng.exited, "the run never left")

	// The turn finishes after the rows are gone: its tail must be dropped, not
	// committed as an orphan run state.
	evs, err := s.rt.Sessions().ListRunEvents(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Kind == sessions.KindDone {
			t.Fatalf("a deleted session collected a run commit: %+v", ev)
		}
	}
}

// stubbornRunEngine ignores cancellation until it is released by the test.
type stubbornRunEngine struct {
	entered chan struct{}
	release chan struct{}
	exited  chan struct{}
}

func (stubbornRunEngine) ID() string { return "stubborn" }

func (e *stubbornRunEngine) Run(_ context.Context, req engine.RunRequest, _ engine.Emitter) (engine.RunResult, error) {
	e.entered <- struct{}{}
	<-e.release
	e.exited <- struct{}{}
	return engine.RunResult{RunID: req.RunID, Engine: "stubborn", Messages: []engine.Message{{Role: "assistant", Type: "text", Content: "late answer"}}}, nil
}

func TestDeleteSessionsBatchStopsRunningTurns(t *testing.T) {
	eng := deleteRunEngine{entered: make(chan struct{}, 2), exited: make(chan struct{}, 2)}
	s, first := newLoggedService(t, eng)
	second, err := s.rt.Sessions().Create(context.Background(), "second")
	if err != nil {
		t.Fatal(err)
	}

	for _, sid := range []string{first, second.ID} {
		if out := s.RunEngine("delete-run", sid, "slow", nil); out["success"] != true {
			t.Fatalf("run %s: %v", sid, out)
		}
	}
	waitSignal(t, eng.entered, "the first run never started")
	waitSignal(t, eng.entered, "the second run never started")

	out := s.DeleteSessionsBatch([]string{first, second.ID})
	if out["success"] != true || out["cancelled"] != 2 || out["deleted"] != 2 || out["stopped"] != 2 {
		t.Fatalf("batch delete: %v", out)
	}
	waitSignal(t, eng.exited, "the first run outlived its session")
	waitSignal(t, eng.exited, "the second run outlived its session")

	if list, err := s.rt.Sessions().List(context.Background(), 10); err != nil || len(list) != 0 {
		t.Fatalf("sessions survived: %+v err=%v", list, err)
	}
}
