package workflow

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// flakyNode fails its first failUntil calls and then succeeds. It counts every
// call so a test can tell a retry from a fresh run.
type flakyNode struct {
	mu        sync.Mutex
	calls     int
	failUntil int
	cancel    context.CancelFunc
}

func (f *flakyNode) Execute(_ context.Context, _ Node, _, _ string, _ RunContext) (string, error) {
	f.mu.Lock()
	f.calls++
	c := f.calls
	f.mu.Unlock()
	if f.cancel != nil {
		f.cancel()
	}
	if c <= f.failUntil {
		return "", fmt.Errorf("transient failure %d", c)
	}
	return "ok", nil
}

func (f *flakyNode) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// askUserProbe counts how often the real ask_user node ran.
type askUserProbe struct {
	mu    sync.Mutex
	calls int
}

func (p *askUserProbe) Execute(ctx context.Context, n Node, input, last string, rc RunContext) (string, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	return (&AskUserNodeExecutor{}).Execute(ctx, n, input, last, rc)
}

func (p *askUserProbe) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type eventLog struct {
	mu     sync.Mutex
	events []Event
}

func (l *eventLog) add(e Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

func (l *eventLog) count(typ string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, e := range l.events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func retryWorkflow(typ string, cfg map[string]any) Definition {
	return Definition{
		ID: "retry-wf", Name: "retry-wf",
		Nodes: []Node{
			{ID: "s", Type: "start"},
			{ID: "n", Type: typ, Prompt: "Your name?", Config: cfg},
			{ID: "e", Type: "end"},
		},
		Edges: []Edge{{From: "s", To: "n"}, {From: "n", To: "e"}},
	}
}

func runFlaky(t *testing.T, f *flakyNode, cfg map[string]any) (string, error, *eventLog) {
	t.Helper()
	dispose, err := RegisterNodeExecutor("flaky_probe", f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dispose)
	log := &eventLog{}
	rc := RunContext{Vars: NewVarBag(), OnEvent: log.add}
	out, err := Execute(context.Background(), retryWorkflow("flaky_probe", cfg), rc)
	return out, err, log
}

func TestNodeRetryRecoversFromTransientFailures(t *testing.T) {
	f := &flakyNode{failUntil: 2}
	out, err, log := runFlaky(t, f, map[string]any{"max_attempts": 3, "retry_backoff_ms": 1})
	if err != nil || out != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if f.callCount() != 3 {
		t.Fatalf("calls = %d, want 3", f.callCount())
	}
	if log.count("node_retry") != 2 {
		t.Fatalf("node_retry events = %d, want 2", log.count("node_retry"))
	}
	// A node that recovers must not look failed: the host routes node_error to
	// proactive signals and attention.
	if log.count("node_error") != 0 {
		t.Fatalf("node_error events = %d, want 0", log.count("node_error"))
	}
}

func TestNodeRetryIsOffByDefault(t *testing.T) {
	f := &flakyNode{failUntil: 1}
	_, err, log := runFlaky(t, f, nil)
	if err == nil {
		t.Fatal("a failing node without a retry policy must fail the run")
	}
	if f.callCount() != 1 {
		t.Fatalf("calls = %d, want 1", f.callCount())
	}
	if log.count("node_error") != 1 || log.count("node_retry") != 0 {
		t.Fatalf("events: node_error=%d node_retry=%d", log.count("node_error"), log.count("node_retry"))
	}
}

func TestNodeRetryStopsWhenAttemptsRunOut(t *testing.T) {
	f := &flakyNode{failUntil: 99}
	_, err, log := runFlaky(t, f, map[string]any{"max_attempts": 2})
	if err == nil {
		t.Fatal("want the last failure")
	}
	if f.callCount() != 2 {
		t.Fatalf("calls = %d, want 2", f.callCount())
	}
	if log.count("node_error") != 1 {
		t.Fatalf("only the final failure is a node_error, got %d", log.count("node_error"))
	}
}

func TestNodeRetryClampsAttempts(t *testing.T) {
	f := &flakyNode{failUntil: 99}
	if _, err, _ := runFlaky(t, f, map[string]any{"max_attempts": 99}); err == nil {
		t.Fatal("want the last failure")
	}
	if f.callCount() != maxNodeAttempts {
		t.Fatalf("calls = %d, want the clamp %d", f.callCount(), maxNodeAttempts)
	}
}

func TestNodeRetryBackoffDoubles(t *testing.T) {
	f := &flakyNode{failUntil: 2}
	start := time.Now()
	if out, err, _ := runFlaky(t, f, map[string]any{"max_attempts": 3, "retry_backoff_ms": 20}); err != nil || out != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if elapsed := time.Since(start); elapsed < 55*time.Millisecond {
		t.Fatalf("waited %s, want at least 20ms + 40ms", elapsed)
	}
}

func TestNodeRetryStopsWhenTheRunIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &flakyNode{failUntil: 99, cancel: cancel}
	dispose, err := RegisterNodeExecutor("flaky_probe", f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dispose)
	rc := RunContext{Vars: NewVarBag()}
	if _, err := Execute(ctx, retryWorkflow("flaky_probe", map[string]any{"max_attempts": 3}), rc); err == nil {
		t.Fatal("want the failure")
	}
	if f.callCount() != 1 {
		t.Fatalf("a cancelled run must not retry, calls = %d", f.callCount())
	}
}

// A pause must stay a pause: retrying ask_user would run it again and lose the
// interrupt.
func TestNodeRetryDoesNotRetryAPause(t *testing.T) {
	probe := &askUserProbe{}
	dispose, err := RegisterNodeExecutor("ask_user_probe", probe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dispose)
	rc := RunContext{
		Vars: NewVarBag(), CheckPointStore: &memCheckPointStore{m: make(map[string][]byte)},
		RunID: "r1", CheckPointID: CheckpointID("retry-wf", "r1"), Input: "in",
	}
	_, err = Execute(context.Background(), retryWorkflow("ask_user_probe", map[string]any{"max_attempts": 3}), rc)
	if _, ok := AsInterrupt(err); !ok {
		t.Fatalf("want an interrupt, got %v", err)
	}
	if probe.callCount() != 1 {
		t.Fatalf("an interrupting node must run once, calls = %d", probe.callCount())
	}
}
