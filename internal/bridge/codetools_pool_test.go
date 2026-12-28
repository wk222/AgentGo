package bridge

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"testing"

	"agentgo/internal/coderuntime"
	"agentgo/internal/governance"
)

// fakeBox records closes and answers its single tool with the root it was
// built for, so a test can tell which project's toolbox served a call.
type fakeBox struct {
	root     string
	closed   atomic.Int32
	mu       sync.Mutex
	listener func(e coderuntime.LSPEvent)
	hasLsn   bool
}

func (f *fakeBox) Tools() []coderuntime.Tool {
	return []coderuntime.Tool{{
		Name:   "code_view",
		Schema: map[string]any{"type": "object"},
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (coderuntime.ToolResult, error) {
			return coderuntime.ToolResult{Content: "served-by:" + f.root}, nil
		},
	}}
}

func (f *fakeBox) LSPStates() map[string]coderuntime.LSPClientInfo { return nil }
func (f *fakeBox) LSPDiagnostics(name string) any                  { return nil }
func (f *fakeBox) StartLSP(ctx context.Context, path string)       {}
func (f *fakeBox) StopAllLSPs(ctx context.Context)                 {}
func (f *fakeBox) SetLSPEventListener(fn func(e coderuntime.LSPEvent)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listener = fn
	f.hasLsn = fn != nil
}

func (f *fakeBox) hasListener() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hasLsn
}
func (f *fakeBox) Close() { f.closed.Add(1) }

type fakeFactory struct {
	built   []string
	boxes   map[string]*fakeBox
	closeFn func(root string)
}

func newFakeFactory() *fakeFactory {
	return &fakeFactory{boxes: map[string]*fakeBox{}}
}

func (f *fakeFactory) build(root string) (coderuntime.Toolbox, func(), error) {
	fb := &fakeBox{root: root}
	f.built = append(f.built, root)
	f.boxes[root] = fb
	return fb, func() { fb.closed.Add(1) }, nil
}

func scopedCtx(root string) context.Context {
	return governance.WithWorkspaceRoot(context.Background(), root)
}

func runView(t *testing.T, rt *routingToolbox, ctx context.Context) string {
	t.Helper()
	var view coderuntime.Tool
	for _, tool := range rt.Tools() {
		if tool.Name == "code_view" {
			view = tool
		}
	}
	if view.Run == nil {
		t.Fatal("code_view missing")
	}
	res, err := view.Run(ctx, "s", "c", "{}")
	if err != nil {
		t.Fatal(err)
	}
	return res.Content
}

func TestRoutingServesEachScopeFromItsOwnProjectBox(t *testing.T) {
	active := t.TempDir()
	other := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)
	defer rt.Close()

	if got := runView(t, rt, context.Background()); !strings.Contains(got, active) {
		t.Fatalf("an unscoped turn must be served by the active root, got %q", got)
	}
	if got := runView(t, rt, scopedCtx(other)); !strings.Contains(got, other) {
		t.Fatalf("a scoped turn must be served by its own project, got %q", got)
	}
	if len(factory.built) != 2 {
		t.Fatalf("expected 2 boxes built lazily, got %v", factory.built)
	}
	// A second call to the same scope reuses the box instead of rebuilding.
	runView(t, rt, scopedCtx(other))
	if len(factory.built) != 2 {
		t.Fatalf("the box must be reused, built=%v", factory.built)
	}
}

func TestPoolEvictsLeastRecentlyUsedWhenFull(t *testing.T) {
	active := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)
	defer rt.Close()

	// Fill the pool past capacity with scoped projects.
	roots := []string{}
	for i := 0; i < codetoolsPoolCap+1; i++ {
		roots = append(roots, t.TempDir())
	}
	for _, root := range roots {
		runView(t, rt, scopedCtx(root))
	}
	// The first project was used longest ago and is not active: it must have
	// been evicted and closed. The active root must never be evicted.
	if factory.boxes[roots[0]].closed.Load() == 0 {
		t.Fatalf("the LRU box should have been closed, built=%v", factory.built)
	}
	if factory.boxes[active] != nil && factory.boxes[active].closed.Load() != 0 {
		t.Fatal("the active root's box must never be evicted")
	}
}

func TestInFlightBoxIsNotEvicted(t *testing.T) {
	active := t.TempDir()
	first := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)
	defer rt.Close()

	// Pin the first project by simulating an in-flight call.
	pb, err := rt.get(first)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < codetoolsPoolCap+2; i++ {
		runView(t, rt, scopedCtx(t.TempDir()))
	}
	if factory.boxes[first].closed.Load() != 0 {
		t.Fatal("a box with an in-flight call must not be closed")
	}
	rt.release(pb)
}

func TestCloseShutsDownEveryBox(t *testing.T) {
	active := t.TempDir()
	other := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)

	runView(t, rt, context.Background())
	runView(t, rt, scopedCtx(other))
	rt.Close()
	for root, fb := range factory.boxes {
		if fb.closed.Load() == 0 {
			t.Fatalf("box for %s was not closed", root)
		}
	}
	// After close, calls fail honestly instead of resurrecting boxes.
	res := runViewResult(rt, context.Background())
	if !strings.Contains(res, "shut down") && !strings.Contains(res, "missing") && res != "" {
		t.Fatalf("post-close calls must not be served, got %q", res)
	}
}

func runViewResult(rt *routingToolbox, ctx context.Context) string {
	for _, tool := range rt.Tools() {
		if tool.Name == "code_view" {
			res, _ := tool.Run(ctx, "s", "c", "{}")
			return res.Content
		}
	}
	return ""
}

func TestProjectStateDirIsPerRoot(t *testing.T) {
	shared := t.TempDir()
	a := projectStateDir(shared, `C:\work\alpha`)
	b := projectStateDir(shared, `C:\work\beta`)
	if a == b {
		t.Fatal("two projects must not share a state dir")
	}
	if !strings.HasPrefix(a, shared) {
		t.Fatalf("state dir must stay below the shared dir: %s", a)
	}

}

func TestListenerFollowsTheActiveRoot(t *testing.T) {
	active := t.TempDir()
	other := t.TempDir()
	factory := newFakeFactory()
	cur := active
	rt := newRoutingToolbox(func() string { return cur }, factory.build)
	defer rt.Close()

	rt.SetLSPEventListener(func(e coderuntime.LSPEvent) {})

	runView(t, rt, context.Background()) // builds active box
	runView(t, rt, scopedCtx(other))     // builds other box

	if !factory.boxes[active].hasListener() {
		t.Fatal("the active box must carry the listener")
	}
	if factory.boxes[other].hasListener() {
		t.Fatal("a non-active box must not carry the listener")
	}

	// Switch active root and retarget: the listener must move.
	cur = other
	rt.retargetListener()
	if !factory.boxes[other].hasListener() {
		t.Fatal("after retarget the new active box must carry the listener")
	}
	if factory.boxes[active].hasListener() {
		t.Fatal("after retarget the demoted box must drop the listener")
	}
}

func TestIdleBoxIsSweptButActiveNever(t *testing.T) {
	active := t.TempDir()
	other := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)
	defer rt.Close()

	runView(t, rt, context.Background()) // active box
	runView(t, rt, scopedCtx(other))     // other box

	// Make both boxes look ancient, then sweep with a small timeout.
	rt.mu.Lock()
	for _, pb := range rt.boxes {
		pb.lastUse.Store(time.Now().Add(-time.Hour).UnixNano())
	}
	rt.mu.Unlock()
	rt.sweepIdle(time.Minute)

	// The close itself runs in the background; wait for it with a deadline.
	deadline := time.Now().Add(3 * time.Second)
	for factory.boxes[other].closed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if factory.boxes[other].closed.Load() == 0 {
		t.Fatal("an idle non-active box must be swept")
	}
	if factory.boxes[active].closed.Load() != 0 {
		t.Fatal("the active root's box is exempt even when idle")
	}
	// The swept project rebuilds lazily on next use: nothing is lost.
	if got := runView(t, rt, scopedCtx(other)); !strings.Contains(got, other) {
		t.Fatalf("a swept project must rebuild on demand, got %q", got)
	}
}

func TestToolSchemasSurviveBoxChurn(t *testing.T) {
	active := t.TempDir()
	factory := newFakeFactory()
	rt := newRoutingToolbox(func() string { return active }, factory.build)
	defer rt.Close()

	first := rt.Tools()
	if len(first) == 0 {
		t.Fatal("no tools")
	}
	before := len(factory.built)

	// Asking for the tool list again must not build anything: the template is
	// captured once and schemas are root-independent.
	rt.Tools()
	rt.Tools()
	if len(factory.built) != before {
		t.Fatalf("the schema list must come from the captured template, built=%v", factory.built)
	}
	// And it stays stable across later calls, whatever happens to boxes.
	if len(rt.Tools()) != len(first) {
		t.Fatal("the tool surface must not change over the toolbox's life")
	}
}
