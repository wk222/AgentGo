package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agentgo/internal/coderuntime"
	"agentgo/internal/governance"
	"agentgo/internal/workspace"
)

// codetoolsPoolCap bounds how many per-project toolboxes stay alive at once.
// Each live box can hold language-server processes, so the pool cannot grow
// with the number of projects the agent touches; four covers the realistic
// "main project plus a couple of neighbours it keeps jumping into".
const codetoolsPoolCap = 4

// pooledBox is one project's toolbox with the bookkeeping the pool needs:
// in-flight calls (refs) so eviction never closes a box mid-edit, the last
// use for LRU, and a closing flag so a box being evicted is never handed out
// again even before its close finishes.
type pooledBox struct {
	root    string
	box     coderuntime.Toolbox
	closeFn func()
	refs    atomic.Int64
	lastUse atomic.Int64 // unixnano
	closing atomic.Bool
}

// routingToolbox is the cross-project answer to the rootBoundToolbox refusal:
// instead of telling the turn it is in the wrong tree, it serves the call from
// a toolbox built for the tree the turn is actually scoped to. Tool schemas do
// not depend on the root, so the tool list is static; every Run resolves the
// governance scope, lazily gets-or-creates that project's box and delegates.
//
// The LSP-facing surface (states, diagnostics, events) belongs to the desktop
// panel, the @mention expander and the protocol adapters — all active-workspace
// features — so it is always served by the active root's box.
type routingToolbox struct {
	activeRoot func() string
	build      func(root string) (coderuntime.Toolbox, func(), error)

	mu       sync.Mutex
	boxes    map[string]*pooledBox // key: canonical root
	listener func(e coderuntime.LSPEvent)
	closed   bool

	// idleTimeout / sweepEvery drive the idle sweeper (codetools_pool_idle.go);
	// mutable before first use so tests can shrink them. stopSweep ends the
	// sweeper goroutine at Close.
	idleTimeout time.Duration
	sweepEvery  time.Duration
	stopSweep   chan struct{}

	// template is the tool schema list captured from the first box built. The
	// schemas do not depend on the root — every box is built by the same code —
	// so the registered tool list must not depend on whether any particular box
	// is alive. Once captured it is never re-derived.
	template   []coderuntime.Tool
	templateOK bool
}

func newRoutingToolbox(activeRoot func() string, build func(root string) (coderuntime.Toolbox, func(), error)) *routingToolbox {
	r := &routingToolbox{
		activeRoot:  activeRoot,
		build:       build,
		boxes:       make(map[string]*pooledBox),
		idleTimeout: codetoolsIdleTimeout,
		sweepEvery:  codetoolsSweepInterval,
		stopSweep:   make(chan struct{}),
	}
	go r.runSweeper()
	return r
}

// canonicalPoolKey normalizes a root the way SamePath does, so the pool does
// not hold two boxes for one folder spelled two ways. It does not stat the
// filesystem: a scope naming a missing folder fails when the box is built,
// with the tool's own error.
func canonicalPoolKey(root string) string {
	abs, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return strings.TrimSpace(root)
	}
	return workspace.CanonicalPathForCompare(abs)
}

func (r *routingToolbox) rootFor(ctx context.Context) string {
	if scoped, ok := governance.WorkspaceRootFromContext(ctx); ok && strings.TrimSpace(scoped) != "" {
		return scoped
	}
	return r.activeRoot()
}

// get returns the live box for root, creating it on first use and evicting the
// least recently used closeable box when the pool is full.
func (r *routingToolbox) get(root string) (*pooledBox, error) {
	key := canonicalPoolKey(root)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, fmt.Errorf("codetools are shut down")
	}
	if pb, ok := r.boxes[key]; ok && !pb.closing.Load() {
		pb.refs.Add(1)
		pb.lastUse.Store(time.Now().UnixNano())
		r.mu.Unlock()
		return pb, nil
	}

	if len(r.boxes) >= codetoolsPoolCap {
		r.evictLRULocked()
	}

	box, closeFn, err := r.build(root)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	pb := &pooledBox{root: root, box: box, closeFn: closeFn}
	pb.refs.Store(1)
	pb.lastUse.Store(time.Now().UnixNano())
	r.boxes[key] = pb
	// The LSP event listener belongs to the active workspace's UI; a box only
	// gets it while it serves the active root.
	if r.listener != nil && sameWorkspacePath(root, r.activeRoot()) {
		box.SetLSPEventListener(r.listener)
	}
	r.mu.Unlock()
	return pb, nil
}

// evictLRULocked closes the least recently used box that no call is in flight
// on. The active root's box is never chosen: the desktop is watching it. When
// nothing is evictable the pool simply grows past its cap for now — refusing
// work would be worse than a temporary extra language server. The caller holds
// r.mu; the close itself runs in the background because it is seconds-slow.
func (r *routingToolbox) evictLRULocked() {
	active := canonicalPoolKey(r.activeRoot())
	type cand struct {
		key string
		pb  *pooledBox
	}
	var cands []cand
	for key, pb := range r.boxes {
		if key == active || pb.closing.Load() || pb.refs.Load() > 0 {
			continue
		}
		cands = append(cands, cand{key, pb})
	}
	if len(cands) == 0 {
		return
	}
	sort.Slice(cands, func(i, j int) bool {
		return cands[i].pb.lastUse.Load() < cands[j].pb.lastUse.Load()
	})
	victim := cands[0]
	victim.pb.closing.Store(true)
	delete(r.boxes, victim.key)
	closeBoxAsync(victim.pb)
	log.Printf("[codetools] pool full: evicted %s", victim.pb.root)
}

// closeBoxAsync closes a pooled box in the background: stopping language
// servers takes seconds and must not stall the call that triggered the
// eviction.
func closeBoxAsync(pb *pooledBox) {
	closeFn, box := pb.closeFn, pb.box
	go func() {
		if box != nil {
			box.Close()
		}
		if closeFn != nil {
			closeFn()
		}
	}()
}

func (r *routingToolbox) release(pb *pooledBox) {
	pb.refs.Add(-1)
}

// activeBox returns the box of the current workspace for the LSP-facing
// surface, or nil when it cannot be built — the panel shows empty states then,
// exactly as when the tools fail to start today.
func (r *routingToolbox) activeBox() coderuntime.Toolbox {
	root := r.activeRoot()
	if strings.TrimSpace(root) == "" {
		return nil
	}
	pb, err := r.get(root)
	if err != nil {
		return nil
	}
	defer r.release(pb)
	return pb.box
}

func (r *routingToolbox) Tools() []coderuntime.Tool {
	// The schema list is captured once from the first box ever built and never
	// re-derived: schemas are identical across roots because every box comes
	// out of the same construction code, and the registered tool surface must
	// not disappear or change because some project's box is down or evicted.
	r.mu.Lock()
	base := r.template
	if !r.templateOK {
		r.mu.Unlock()
		ab := r.activeBox()
		if ab == nil {
			return nil
		}
		r.mu.Lock()
		if !r.templateOK {
			r.template = ab.Tools()
			r.templateOK = true
		}
		base = r.template
	}
	r.mu.Unlock()
	if len(base) == 0 {
		return nil
	}
	out := make([]coderuntime.Tool, len(base))
	for i, t := range base {
		name := t.Name
		tool := t
		tool.Run = func(ctx context.Context, sessionID, callID, argsJSON string) (coderuntime.ToolResult, error) {
			root := r.rootFor(ctx)
			if strings.TrimSpace(root) == "" {
				return coderuntime.ToolResult{Content: "没有选定工作区，代码工具不可用。", IsError: true}, nil
			}
			pb, err := r.get(root)
			if err != nil {
				return coderuntime.ToolResult{Content: fmt.Sprintf("代码工具在 %s 启动失败: %v", root, err), IsError: true}, nil
			}
			defer r.release(pb)
			for _, bt := range pb.box.Tools() {
				if bt.Name == name {
					return bt.Run(ctx, sessionID, callID, argsJSON)
				}
			}
			return coderuntime.ToolResult{Content: "tool " + name + " missing in project toolbox", IsError: true}, nil
		}
		out[i] = tool
	}
	return out
}

func (r *routingToolbox) LSPStates() map[string]coderuntime.LSPClientInfo {
	if ab := r.activeBox(); ab != nil {
		return ab.LSPStates()
	}
	return nil
}

func (r *routingToolbox) LSPDiagnostics(name string) any {
	if ab := r.activeBox(); ab != nil {
		return ab.LSPDiagnostics(name)
	}
	return nil
}

func (r *routingToolbox) StartLSP(ctx context.Context, path string) {
	if ab := r.activeBox(); ab != nil {
		ab.StartLSP(ctx, path)
	}
}

func (r *routingToolbox) StopAllLSPs(ctx context.Context) {
	if ab := r.activeBox(); ab != nil {
		ab.StopAllLSPs(ctx)
	}
}

func (r *routingToolbox) SetLSPEventListener(fn func(e coderuntime.LSPEvent)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listener = fn
	r.applyListenerLocked()
}

// retargetListener moves the UI listener onto the box of the current active
// root after a workspace switch.
func (r *routingToolbox) retargetListener() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.applyListenerLocked()
}

func (r *routingToolbox) applyListenerLocked() {
	active := canonicalPoolKey(r.activeRoot())
	for key, pb := range r.boxes {
		if key == active {
			pb.box.SetLSPEventListener(r.listener)
		} else {
			pb.box.SetLSPEventListener(nil)
		}
	}
}

func (r *routingToolbox) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	close(r.stopSweep)
	boxes := make([]*pooledBox, 0, len(r.boxes))
	for key, pb := range r.boxes {
		pb.closing.Store(true)
		boxes = append(boxes, pb)
		delete(r.boxes, key)
	}
	r.mu.Unlock()
	for _, pb := range boxes {
		if pb.box != nil {
			pb.box.Close()
		}
		if pb.closeFn != nil {
			pb.closeFn()
		}
	}
}

// projectStateDir is the per-project state directory below the shared
// codetools data dir. The semantic index keeps its codeindex.json there:
// shared between projects it would be overwritten by whichever project indexed
// last, and the index would serve another tree's chunks.
func projectStateDir(sharedDir, root string) string {
	sum := sha256.Sum256([]byte(canonicalPoolKey(root)))
	return filepath.Join(sharedDir, "projects", hex.EncodeToString(sum[:8]))
}
