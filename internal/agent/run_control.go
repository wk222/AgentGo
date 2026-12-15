package agent

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
)

// RunControl tracks the cancellable executions of each session and the mid-turn
// steer inbox.
//
// A session can hold more than one execution: a turn resumed after an approval
// runs while the next turn may already be starting. Each execution therefore
// registers its own RunHandle, and a handle only ever ends itself. A single value
// per session used to be overwritten by whoever registered last, which left the
// run that started first impossible to stop.
type RunControl struct {
	mu sync.Mutex
	// runs holds the live handles of each session, oldest first.
	runs   map[string][]*RunHandle
	steers map[string][]string
	// activity is the watchdog's view of each run (see run_activity.go).
	activity map[string]*runActivity
}

// RunHandle is one registered execution. It is the unit of cancellation: stopping
// the session stops every handle, while a handle ending removes only itself.
// Methods tolerate a nil handle, so a caller without a control can use the value
// Begin returns directly.
type RunHandle struct {
	control   *RunControl
	sessionID string
	started   time.Time
	// cancel is ADK's agent cancel, ctxCancel the context this leg runs under.
	// Both are guarded by control.mu.
	cancel    adk.AgentCancelFunc
	ctxCancel context.CancelFunc
}

func NewRunControl() *RunControl {
	return &RunControl{
		runs:   make(map[string][]*RunHandle),
		steers: make(map[string][]string),
	}
}

// Begin registers a new execution of a session and returns its handle.
func (c *RunControl) Begin(sessionID string) *RunHandle {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" {
		return nil
	}
	h := &RunHandle{control: c, sessionID: sessionID, started: time.Now()}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = make(map[string][]*RunHandle)
	}
	c.runs[sessionID] = append(c.runs[sessionID], h)
	return h
}

// SetCancel gives this execution ADK's agent-cancel handle.
func (h *RunHandle) SetCancel(fn adk.AgentCancelFunc) {
	if h == nil || h.control == nil || fn == nil {
		return
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	h.cancel = fn
}

// SetCtxCancel gives this execution the cancel function of its run context.
func (h *RunHandle) SetCtxCancel(fn context.CancelFunc) {
	if h == nil || h.control == nil || fn == nil {
		return
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	h.ctxCancel = fn
}

// End removes this execution. It never touches another run of the same session.
func (h *RunHandle) End() {
	if h == nil || h.control == nil {
		return
	}
	c := h.control
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.runs[h.sessionID]
	for i, other := range list {
		if other == h {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) > 0 {
		c.runs[h.sessionID] = list
		return
	}
	delete(c.runs, h.sessionID)
	// The watchdog's activity record belongs to the execution that just ended. It
	// is only dropped with the session's last handle: another leg still running
	// needs its own.
	delete(c.activity, h.sessionID)
	// The steers stay. A leg of a turn ends here - the first one when it stops for an approval, or when
	// runADK returns to run() - and the person's instructions are still waiting to be read: they are read
	// when the turn ends (maybeContinue), which is after this and, for a turn that paused, in a later leg.
	// Dropping them here threw away every steer that was queued while the model was working. Stale ones are
	// discarded when the next turn starts (DropSteers).
}

// Cancel stops exactly this execution: ADK's agent cancel plus its context.
func (h *RunHandle) Cancel() bool {
	if h == nil || h.control == nil {
		return false
	}
	h.control.mu.Lock()
	fn, ctxFn := h.cancel, h.ctxCancel
	h.control.mu.Unlock()

	called := false
	if fn != nil {
		_, _ = fn(adk.WithAgentCancelMode(adk.CancelImmediate))
		called = true
	}
	if ctxFn != nil {
		ctxFn()
		called = true
	}
	return called
}

// DropSteers discards the instructions still queued for a session. A new turn starts with none: what was
// queued during a turn that ended without reading it (it failed, or was stopped) must not turn up at the end
// of the next one, where it would be about something else.
func (c *RunControl) DropSteers(sessionID string) {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.steers, sessionID)
}

// RunningSession is one session with a cancellable run, and when it started.
type RunningSession struct {
	SessionID string
	StartedAt time.Time
}

// Running lists the sessions that have a cancellable run right now, oldest first.
// This is the one list that also covers runs resumed after an approval or an
// answer, which do not go through the engine router.
func (c *RunControl) Running() []RunningSession {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]RunningSession, 0, len(c.runs))
	for id, list := range c.runs {
		if len(list) == 0 {
			continue
		}
		out = append(out, RunningSession{SessionID: id, StartedAt: list[0].started})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

// IsRunning reports whether a given session has an active cancellable execution.
func (c *RunControl) IsRunning(sessionID string) bool {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.runs[sessionID]) > 0
}

// AddSteer queues a mid-turn instruction for a currently executing session.
func (c *RunControl) AddSteer(sessionID, instruction string) bool {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" || instruction == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.runs[sessionID]) == 0 {
		return false
	}
	c.steers[sessionID] = append(c.steers[sessionID], instruction)
	return true
}

// DrainSteers returns and clears all queued steer instructions for a session.
func (c *RunControl) DrainSteers(sessionID string) []string {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.steers[sessionID]
	if len(list) > 0 {
		delete(c.steers, sessionID)
	}
	return list
}

// Active reports how many sessions currently have a cancellable run.
func (c *RunControl) Active() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, list := range c.runs {
		if len(list) > 0 {
			n++
		}
	}
	return n
}

// CancelSession requests cancellation of every execution of a session, including
// a leg that started before the latest one registered.
func (c *RunControl) CancelSession(sessionID string) bool {
	sessionID = runControlSessionID(sessionID)
	if c == nil || sessionID == "" {
		return false
	}
	c.mu.Lock()
	list := append([]*RunHandle(nil), c.runs[sessionID]...)
	c.mu.Unlock()

	called := false
	for _, h := range list {
		if h.Cancel() {
			called = true
		}
	}
	return called
}

func runControlSessionID(id string) string {
	return strings.TrimPrefix(strings.TrimSpace(id), "agentic:")
}
