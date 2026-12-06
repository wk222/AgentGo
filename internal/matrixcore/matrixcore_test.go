package matrixcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGateRefusesTheSameEventTwice(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 3, DedupWindow: time.Minute})
	o := Origin{EventID: "e1", RootID: "e1"}

	tk, err := g.Admit("matrix", o)
	if err != nil {
		t.Fatalf("first admit: %v", err)
	}
	tk.Release()

	if _, err := g.Admit("matrix", o); err != ErrDuplicate {
		t.Fatalf("second admit = %v, want ErrDuplicate", err)
	}
}

func TestGateRefusesASecondRunOnABusySession(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 3, DedupWindow: time.Minute})
	first, err := g.Admit("matrix", Origin{EventID: "a"})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := g.Admit("matrix", Origin{EventID: "b"}); err != ErrBusy {
		t.Fatalf("second = %v, want ErrBusy", err)
	}
	first.Release()
	if _, err := g.Admit("matrix", Origin{EventID: "b"}); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestGateDepthStopsAFollowUpChain(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 1, DedupWindow: time.Minute})

	direct, err := g.Admit("matrix", Origin{EventID: "e0", RootID: "e0", Depth: 0})
	if err != nil {
		t.Fatalf("depth 0: %v", err)
	}
	direct.Release()

	one, err := g.Admit("matrix", Origin{EventID: "e1", RootID: "e0", Depth: 1})
	if err != nil {
		t.Fatalf("depth 1: %v", err)
	}
	one.Release()

	if _, err := g.Admit("matrix", Origin{EventID: "e2", RootID: "e0", Depth: 2}); err != ErrTooDeep {
		t.Fatalf("depth 2 = %v, want ErrTooDeep", err)
	}
}

func TestGateForgetsAnOldEvent(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 3, DedupWindow: time.Minute})
	now := time.Unix(1000, 0)
	g.now = func() time.Time { return now }

	tk, err := g.Admit("matrix", Origin{EventID: "e1"})
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	tk.Release()

	now = now.Add(2 * time.Minute)
	if _, err := g.Admit("matrix", Origin{EventID: "e1"}); err != nil {
		t.Fatalf("after the window the event should be runnable again: %v", err)
	}
}

func TestAChainStopsAtItsRunBudget(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 5, DedupWindow: time.Minute, MaxRunsPerChain: 2})
	for i := 0; i < 2; i++ {
		tk, err := g.Admit("matrix", Origin{RootID: "r", EventID: fmt.Sprint(i)})
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		tk.Release()
	}
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "third"}); err != ErrRunBudget {
		t.Fatalf("third run = %v, want ErrRunBudget", err)
	}
	// Another chain is not taxed by this one.
	if _, err := g.Admit("matrix", Origin{RootID: "other", EventID: "o1"}); err != nil {
		t.Fatalf("other chain: %v", err)
	}
}

func TestAChainStopsAtItsTokenBudget(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 5, DedupWindow: time.Minute, MaxTokensPerChain: 1000})
	tk, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	tk.Release()

	g.AddChainTokens("r", 900)
	tk2, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e2"})
	if err != nil {
		t.Fatalf("under budget refused: %v", err)
	}
	tk2.Release()

	g.AddChainTokens("r", 200) // 1100 >= 1000
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e3"}); err != ErrTokenBudget {
		t.Fatalf("over budget = %v, want ErrTokenBudget", err)
	}
	// The budget is per chain: a neighbour still runs.
	if _, err := g.Admit("matrix", Origin{RootID: "neighbour", EventID: "n1"}); err != nil {
		t.Fatalf("neighbour: %v", err)
	}
}

func TestBusyRefusalsDoNotSpendTheChainBudget(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 5, DedupWindow: time.Minute, MaxRunsPerChain: 2})
	tk, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	// Held: the second event is a busy refusal, and costs the chain nothing.
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e2"}); err != ErrBusy {
		t.Fatalf("second = %v, want ErrBusy", err)
	}
	tk.Release()
	// The busy refusal did not spend the budget: one more run still fits.
	tk2, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e3"})
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	tk2.Release()
	// The two admitted runs are all the chain had.
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e4"}); err != ErrRunBudget {
		t.Fatalf("third = %v, want ErrRunBudget", err)
	}
}

func TestAChainForgetsItsBudgetAfterTheWindow(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 5, DedupWindow: time.Minute, MaxRunsPerChain: 1})
	now := time.Unix(1000, 0)
	g.now = func() time.Time { return now }

	tk, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	tk.Release()
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e2"}); err != ErrRunBudget {
		t.Fatalf("second = %v, want ErrRunBudget", err)
	}

	now = now.Add(2 * time.Minute)
	if _, err := g.Admit("matrix", Origin{RootID: "r", EventID: "e3"}); err != nil {
		t.Fatalf("after the window the budget should reset: %v", err)
	}
}

func TestOriginNextAdvancesDepthAndKeepsTheRoot(t *testing.T) {
	root := Origin{EventID: "e0", RootID: "e0", Depth: 0}
	n := root.Next()
	if n.Depth != 1 || n.RootID != "e0" {
		t.Fatalf("next = %+v, want depth 1 with root e0", n)
	}
	nn := n.Next()
	if nn.Depth != 2 || nn.RootID != "e0" {
		t.Fatalf("next next = %+v, want depth 2 with root e0", nn)
	}
}

func TestOriginTravelsOnTheContext(t *testing.T) {
	o := Origin{EventID: "e1", RootID: "e1", Depth: 2}
	got := OriginFrom(WithOrigin(context.Background(), o))
	if got != o {
		t.Fatalf("got %+v, want %+v", got, o)
	}
}

func TestIdentityIgnoresNothingButIsStableAcrossMapOrder(t *testing.T) {
	a := Event{Type: "workflow.done", Source: "wf", SessionID: "s", Payload: map[string]string{"x": "1", "y": "2"}}
	b := Event{Type: "workflow.done", Source: "wf", SessionID: "s", Payload: map[string]string{"y": "2", "x": "1"}}
	if Identity(a) != Identity(b) {
		t.Fatal("payload order changed the identity")
	}
	c := Event{Type: "workflow.done", Source: "wf", SessionID: "s", Payload: map[string]string{"x": "1", "y": "3"}}
	if Identity(a) == Identity(c) {
		t.Fatal("a different payload kept the identity")
	}
}

func TestLedgerRoundTripsAndSkipsAHalfWrittenLine(t *testing.T) {
	l := NewLedger(t.TempDir())
	if err := l.Append(Record{EventID: "e1", Outcome: OutcomeRan, Depth: 0}); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(Record{EventID: "e2", Outcome: OutcomeRefused, Reason: ErrBusy.Error(), Depth: 1}); err != nil {
		t.Fatal(err)
	}
	// A process killed mid-write leaves a line with no closing brace.
	f, err := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"at":1,"event_id":"e3","outc`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	got, err := l.Read(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("read %d records, want 2 (the partial line must be skipped)", len(got))
	}
	if got[0].EventID != "e1" || got[1].EventID != "e2" {
		t.Fatalf("order = %s,%s", got[0].EventID, got[1].EventID)
	}
}

func TestLedgerReadKeepsTheTail(t *testing.T) {
	l := NewLedger(t.TempDir())
	for _, id := range []string{"a", "b", "c"} {
		_ = l.Append(Record{EventID: id, Outcome: OutcomeRan})
	}
	got, err := l.Read(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].EventID != "b" || got[1].EventID != "c" {
		t.Fatalf("tail = %+v", got)
	}
}

func TestLedgerRotatesInsteadOfGrowingForever(t *testing.T) {
	l := NewLedger(t.TempDir())
	l.maxBytes = 200
	for i := 0; i < 20; i++ {
		_ = l.Append(Record{EventID: strings.Repeat("x", 40), Outcome: OutcomeRan})
	}
	if _, err := os.Stat(l.Path() + ".1"); err != nil {
		t.Fatalf("expected a rotated file: %v", err)
	}
	fi, err := os.Stat(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > l.maxBytes {
		t.Fatalf("current file is %d bytes, over the %d cap", fi.Size(), l.maxBytes)
	}
}

func TestDisabledLedgerWritesNothingAndDoesNotFail(t *testing.T) {
	l := NewLedger("")
	if l.Path() != "" {
		t.Fatalf("path = %q, want empty", l.Path())
	}
	if err := l.Append(Record{EventID: "e"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	got, err := l.Read(0)
	if err != nil || got != nil {
		t.Fatalf("read = %v, %v", got, err)
	}
}

func TestSummarizeCountsOutcomesAndReasons(t *testing.T) {
	s := Summarize([]Record{
		{Outcome: OutcomeRan, Depth: 0},
		{Outcome: OutcomeRan, Depth: 2},
		{Outcome: OutcomeRefused, Reason: ErrBusy.Error()},
		{Outcome: OutcomeRefused, Reason: ErrBusy.Error()},
		{Outcome: OutcomePaused},
		{Outcome: OutcomeFailed},
	})
	if s.Total != 6 || s.Ran != 2 || s.Refused[ErrBusy.Error()] != 2 || s.Paused != 1 || s.Failed != 1 || s.MaxDepth != 2 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestParkedSessionIsHeldUntilResume(t *testing.T) {
	k := NewKernel(t.TempDir(), KernelConfig{MaxDepth: 3, DedupWindow: time.Minute})
	tk, err := k.Admit("matrix", Origin{EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	k.Park("matrix", tk)
	if !k.Parked("matrix") {
		t.Fatal("a parked session should read as parked")
	}
	if _, err := k.Admit("matrix", Origin{EventID: "e2"}); err != ErrBusy {
		t.Fatalf("a parked session took another run: %v", err)
	}
	k.Resume("matrix")
	if k.Parked("matrix") {
		t.Fatal("resume left the session parked")
	}
	if _, err := k.Admit("matrix", Origin{EventID: "e2"}); err != nil {
		t.Fatalf("after resume: %v", err)
	}
}

func TestNilKernelAdmitsEverything(t *testing.T) {
	var k *Kernel
	tk, err := k.Admit("matrix", Origin{EventID: "e1"})
	if err != nil || tk == nil {
		t.Fatalf("nil kernel admit = %v, %v", tk, err)
	}
	tk.Release()
	k.RecordRefusal(Origin{EventID: "e1"}, "workflow.done", "wf", "s", ErrBusy)
	k.Resume("matrix")
	if err := k.Ledger().Append(Record{EventID: "x"}); err != nil {
		t.Fatalf("nil ledger append: %v", err)
	}
	if (KernelConfig{}) != k.Limits() {
		t.Fatalf("nil kernel limits = %+v", k.Limits())
	}
	k.AddChainTokens("r", 100)
}

func TestConcurrentAdmitsAdmitExactlyOne(t *testing.T) {
	g := NewGate(KernelConfig{MaxDepth: 5, DedupWindow: time.Minute})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var held []*Ticket
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// The ticket is held, not released: releasing inside the goroutine
			// would let the next one in and the test would prove nothing.
			if tk, err := g.Admit("matrix", Origin{EventID: string(rune('a' + i))}); err == nil {
				mu.Lock()
				held = append(held, tk)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if len(held) != 1 {
		t.Fatalf("%d runs admitted at once; the gate must serialise a session", len(held))
	}
	held[0].Release()
	if _, err := g.Admit("matrix", Origin{EventID: "z"}); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestLedgerIsCreatedUnderTheDataDir(t *testing.T) {
	dir := t.TempDir()
	l := NewLedger(dir)
	if err := l.Append(Record{EventID: "e"}); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "matrix", "ledger.jsonl"); l.Path() != want {
		t.Fatalf("path = %q, want %q", l.Path(), want)
	}
}

func TestStampOriginRoundTripsThroughThePayload(t *testing.T) {
	p := StampOrigin(Origin{RootID: "r1", Depth: 2}, map[string]string{"output": "x"})
	o, ok := OriginFromPayload(p)
	if !ok || o.RootID != "r1" || o.Depth != 2 {
		t.Fatalf("round trip = %+v ok=%v", o, ok)
	}
	if p["output"] != "x" {
		t.Fatalf("the payload lost its own content: %v", p)
	}
}

func TestAZeroOriginStampsNothing(t *testing.T) {
	p := StampOrigin(Origin{}, map[string]string{"output": "x"})
	if _, ok := OriginFromPayload(p); ok {
		t.Fatal("an unstamped payload read as chained")
	}
	if len(p) != 1 {
		t.Fatalf("the payload grew: %v", p)
	}
}

func TestAPayloadWithARootButNoDepthStillChains(t *testing.T) {
	o, ok := OriginFromPayload(map[string]string{KeyRoot: "r1"})
	if !ok || o.RootID != "r1" || o.Depth != 0 {
		t.Fatalf("defensive read = %+v ok=%v", o, ok)
	}
}
