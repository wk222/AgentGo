package agent

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
)

// Host lines written between turns (a rollback note, a watchdog report, a
// background task notice) must reach both the UI transcript and the log the
// model replays. They cannot always be appended at once: a provider rejects a
// user turn inserted between an assistant tool call and its results, and that is
// exactly the tail a run in progress or paused for an approval leaves behind.
// So the runner writes when the session is idle and queues otherwise, flushing
// once a run or a resume has finished the turn.

type conversationLine struct {
	role    string
	content string
	eventID string
}

type conversationMirror struct {
	mu        sync.Mutex
	queued    map[string][]conversationLine
	suspended map[string]bool
	failures  atomic.Uint64
}

func conversationSessionID(id string) string {
	return strings.TrimPrefix(strings.TrimSpace(id), "agentic:")
}

func (m *conversationMirror) enqueue(sessionID string, line conversationLine) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.queued == nil {
		m.queued = make(map[string][]conversationLine)
	}
	m.queued[sessionID] = append(m.queued[sessionID], line)
}

func (m *conversationMirror) take(sessionID string) []conversationLine {
	m.mu.Lock()
	defer m.mu.Unlock()
	lines := m.queued[sessionID]
	delete(m.queued, sessionID)
	return lines
}

func (m *conversationMirror) putBack(sessionID string, lines []conversationLine) {
	if len(lines) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.queued == nil {
		m.queued = make(map[string][]conversationLine)
	}
	m.queued[sessionID] = append(append([]conversationLine(nil), lines...), m.queued[sessionID]...)
}

func (m *conversationMirror) setSuspended(sessionID string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !on {
		delete(m.suspended, sessionID)
		return
	}
	if m.suspended == nil {
		m.suspended = make(map[string]bool)
	}
	m.suspended[sessionID] = true
}

func (m *conversationMirror) isSuspended(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.suspended[sessionID]
}

func (m *conversationMirror) forget(sessionID string) []conversationLine {
	lines := m.take(sessionID)
	m.setSuspended(sessionID, false)
	return lines
}

// AppendConversationLine writes a host-authored line into the session's model
// context. While a run owns the session — or the turn is paused for an approval
// — the line waits, and the run that finishes the turn flushes it in order.
func (r *Runner) AppendConversationLine(ctx context.Context, sessionID, role, content, eventID string) error {
	if r == nil || r.runtimeSessions == nil {
		return nil
	}
	clean := conversationSessionID(sessionID)
	if clean == "" || strings.TrimSpace(content) == "" {
		return nil
	}
	line := conversationLine{role: role, content: content, eventID: eventID}
	if r.mirrorBusy(clean) {
		r.mirror.enqueue(clean, line)
		return nil
	}
	return r.writeConversationLine(ctx, clean, line)
}

// mirrorBusy reports whether appending right now could land between a tool call
// and its result, or between a user turn and the reply it is still producing.
func (r *Runner) mirrorBusy(clean string) bool {
	if r.mirror.isSuspended(clean) {
		return true
	}
	return r.runControl != nil && r.runControl.IsRunning(clean)
}

func (r *Runner) writeConversationLine(ctx context.Context, clean string, line conversationLine) error {
	err := r.runtimeSessions.appendConversationLine(ctx, clean, line.role, line.content, line.eventID)
	if err != nil {
		r.mirror.failures.Add(1)
	}
	return err
}

// finishTurnMirror is the run/resume epilogue: a turn that ended paused stays
// suspended, and anything else releases the queued lines now that the log has a
// legal tail again. Continuation legs are part of the same turn and do not
// flush.
func (r *Runner) finishTurnMirror(ctx context.Context, sessionID string, res *RunResult) {
	if r == nil || r.runtimeSessions == nil {
		return
	}
	clean := conversationSessionID(sessionID)
	if clean == "" || continuingTurn(ctx) {
		return
	}
	if res != nil && res.PendingApproval != nil {
		r.mirror.setSuspended(clean, true)
		return
	}
	r.mirror.setSuspended(clean, false)
	// Another leg of the turn still holds the session; it will flush on its way out.
	if r.runControl != nil && r.runControl.IsRunning(clean) {
		return
	}
	r.flushConversationLines(clean)
}

// flushConversationLines writes the queued lines in order. On failure the rest
// stays queued (a later turn retries with the same event ids), and the failure
// is counted for the status view.
func (r *Runner) flushConversationLines(sessionID string) {
	lines := r.mirror.take(sessionID)
	for i, line := range lines {
		// The run's context is usually already cancelled here; a stored note
		// must survive that, exactly like the transcript row it mirrors.
		if err := r.writeConversationLine(context.Background(), sessionID, line); err != nil {
			r.mirror.putBack(sessionID, lines[i:])
			return
		}
	}
}

// EndPausedTurn is the epilogue for a paused turn that will not be resumed: the
// person rejected the approval, or the question was discarded. The session is
// idle again, so the host lines that waited for a legal tail can be written.
func (r *Runner) EndPausedTurn(sessionID string) {
	if r == nil {
		return
	}
	clean := conversationSessionID(sessionID)
	if clean == "" {
		return
	}
	r.mirror.setSuspended(clean, false)
	if r.runControl != nil && r.runControl.IsRunning(clean) {
		return
	}
	r.flushConversationLines(clean)
}

// ForgetConversationLines drops what a deleted conversation still had waiting
// and clears its pause marker.
func (r *Runner) ForgetConversationLines(sessionID string) {
	if r == nil {
		return
	}
	r.mirror.forget(conversationSessionID(sessionID))
}

// MirrorFailures is how many host lines never reached the model log. A growing
// number means the model is missing what the person can see.
func (r *Runner) MirrorFailures() uint64 {
	if r == nil {
		return 0
	}
	return r.mirror.failures.Load()
}

// QueuedConversationLines is how many host lines are waiting for an idle tail.
func (r *Runner) QueuedConversationLines() int {
	if r == nil {
		return 0
	}
	r.mirror.mu.Lock()
	defer r.mirror.mu.Unlock()
	total := 0
	for _, lines := range r.mirror.queued {
		total += len(lines)
	}
	return total
}
