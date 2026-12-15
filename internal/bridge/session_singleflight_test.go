package bridge

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentgo/internal/engine"
)

// singleFlightEngine holds its run open until released, and can be run more than
// once (unlike blockEngine, whose entered channel closes once).
type singleFlightEngine struct {
	once    sync.Once
	entered chan struct{}
	release chan struct{}
	runs    atomic.Int32
}

func (*singleFlightEngine) ID() string { return "single-flight" }

func (e *singleFlightEngine) Run(ctx context.Context, req engine.RunRequest, em engine.Emitter) (engine.RunResult, error) {
	e.runs.Add(1)
	e.once.Do(func() { close(e.entered) })
	select {
	case <-e.release:
	case <-ctx.Done():
	}
	em.Token("ok")
	return engine.RunResult{Messages: []engine.Message{{Role: "assistant", Type: "text", Content: "done " + req.Input}}}, nil
}

func waitTurnIdle(t *testing.T, rt *Runtime, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, busy := rt.turnGate.holder(sessionID); !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the session never became idle")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// One conversation, one turn: while the first is in flight RunEngine refuses the
// second instead of starting a goroutine that would interleave with it.
func TestRunEngineRefusesASecondTurnOfOneConversation(t *testing.T) {
	eng := &singleFlightEngine{entered: make(chan struct{}), release: make(chan struct{})}
	s, sid := newLoggedService(t, eng)

	first := s.RunEngine("", sid, "first", nil)
	if first["success"] != true {
		t.Fatalf("first run: %v", first)
	}
	select {
	case <-eng.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first run never started")
	}

	second := s.RunEngine("", sid, "second", nil)
	if second["success"] != false || second["busy"] != true || second["error"] != busyTurnMessage {
		t.Fatalf("the second turn of a busy conversation was not refused: %v", second)
	}
	if holder, _ := second["holder_run_id"].(string); holder == "" {
		t.Fatalf("the refusal must name the running turn: %v", second)
	}

	close(eng.release)
	waitTurnIdle(t, s.rt, sid)
	if n := eng.runs.Load(); n != 1 {
		t.Fatalf("refused turn still reached the engine: %d runs", n)
	}

	// The same conversation accepts a turn again once the first has finished.
	third := s.RunEngine("", sid, "third", nil)
	if third["success"] != true {
		t.Fatalf("a turn after the first finished: %v", third)
	}
	waitTurnIdle(t, s.rt, sid)
}

// The refusal reaches every transport at the shared funnel, and a client waiting
// for done gets one (carrying the reason) instead of waiting forever.
func TestRefusedTurnEmitsDoneAndStoresNothing(t *testing.T) {
	eng := &singleFlightEngine{entered: make(chan struct{}), release: make(chan struct{})}
	s, sid := newLoggedService(t, eng)

	started := make(chan struct{})
	go func() {
		defer close(started)
		s.runEngineTurn(context.Background(), engine.RunRequest{SessionID: sid, Input: "first"}, nil)
	}()
	<-eng.entered

	var events []engine.Event
	res := s.runEngineTurn(context.Background(), engine.RunRequest{SessionID: sid, Input: "second"},
		engine.SinkFunc(func(ev engine.Event) { events = append(events, ev) }))
	if res.Error != busyTurnMessage || res.Reason != "busy" {
		t.Fatalf("refused result = %+v", res)
	}
	if len(events) != 1 || events[0].Type != engine.EventDone {
		t.Fatalf("a refused turn must end with exactly one done: %+v", events)
	}
	if events[0].Payload["reason"] != "busy" || events[0].Payload["error"] != busyTurnMessage {
		t.Fatalf("done payload = %+v", events[0].Payload)
	}

	close(eng.release)
	<-started
	waitTurnIdle(t, s.rt, sid)

	rows, err := s.rt.Sessions().GetMessages(context.Background(), sid, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rows {
		if m.Role == "user" && m.Content == "second" {
			t.Fatalf("a refused turn must not write to the transcript: %+v", rows)
		}
	}
	if n := eng.runs.Load(); n != 1 {
		t.Fatalf("refused turn reached the engine %d times", n)
	}
}

// A conversation whose turn has left can take the next one; ids are independent,
// so a turn of one session is not blocked by another session's run.
func TestTurnsOfDifferentConversationsRunTogether(t *testing.T) {
	eng := &singleFlightEngine{entered: make(chan struct{}), release: make(chan struct{})}
	s, sid := newLoggedService(t, eng)
	other, err := s.rt.Sessions().Create(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}

	first := s.RunEngine("", sid, "one", nil)
	select {
	case <-eng.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first run never started")
	}
	second := s.RunEngine("", other.ID, "two", nil)
	if second["success"] != true {
		t.Fatalf("another conversation was blocked by the first: %v", second)
	}
	close(eng.release)
	waitTurnIdle(t, s.rt, sid)
	waitTurnIdle(t, s.rt, other.ID)
	if first["run_id"] == second["run_id"] {
		t.Fatal("two runs shared one id")
	}
}
