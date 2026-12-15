package bridge

import (
	"context"
	"strings"
	"sync"
	"time"

	"agentgo/internal/applog"
	"agentgo/internal/checkpoint"
)

// sessionStopWait bounds how long a delete waits for a signalled run to actually
// leave before reporting the stop as unconfirmed. A var so tests can shorten it.
var sessionStopWait = 2 * time.Second

// turnGate gives a conversation one turn at a time. Two turns of the same
// session would share its ADK checkpoint and transcript: the second would be
// interleaved with the first and cancelling the session could only reach one of
// them. The second turn is refused instead. The zero value is ready to use.
type turnGate struct {
	mu   sync.Mutex
	held map[string]string // session id -> run id of the turn that holds it
}

// begin claims sessionID for runID. ok is false when another turn holds it, and
// holder names that turn's run id.
func (g *turnGate) begin(sessionID, runID string) (holder string, ok bool) {
	sessionID = cleanRunSessionID(sessionID)
	if sessionID == "" {
		return "", true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if held, busy := g.held[sessionID]; busy && held != runID {
		return held, false
	}
	if g.held == nil {
		g.held = make(map[string]string)
	}
	g.held[sessionID] = runID
	return "", true
}

// end releases the claim, but only the one this run made.
func (g *turnGate) end(sessionID, runID string) {
	sessionID = cleanRunSessionID(sessionID)
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held[sessionID] == runID {
		delete(g.held, sessionID)
	}
}

// holder reports the run that holds a conversation, if any.
func (g *turnGate) holder(sessionID string) (string, bool) {
	sessionID = cleanRunSessionID(sessionID)
	if sessionID == "" {
		return "", false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	id, ok := g.held[sessionID]
	return id, ok
}

// beginTurn claims the conversation for one turn. A refusal names the turn that
// is already running so the caller can say something useful.
func (rt *Runtime) beginTurn(sessionID, runID string) (end func(), holder string, ok bool) {
	if cleanRunSessionID(sessionID) == "" {
		return func() {}, "", true
	}
	if held, free := rt.turnGate.begin(sessionID, runID); !free {
		return nil, held, false
	}
	return func() { rt.turnGate.end(sessionID, runID) }, "", true
}

func cleanRunSessionID(id string) string {
	return strings.TrimPrefix(strings.TrimSpace(id), "agentic:")
}

// sessionBusy reports whether a turn is still executing for the session.
func (rt *Runtime) sessionBusy(sessionID string) bool {
	clean := cleanRunSessionID(sessionID)
	if clean == "" {
		return false
	}
	if runner := rt.AgentRunner(); runner != nil && runner.IsSessionRunning(clean) {
		return true
	}
	if rt.engineRouter != nil {
		for _, run := range rt.engineRouter.Active() {
			if cleanRunSessionID(run.SessionID) == clean {
				return true
			}
		}
	}
	return false
}

// runningSessionIDs lists the sessions with a turn in flight, from both the
// engine router and the agent runner.
func (rt *Runtime) runningSessionIDs() []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		id = cleanRunSessionID(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if rt.engineRouter != nil {
		for _, run := range rt.engineRouter.Active() {
			add(run.SessionID)
		}
	}
	if runner := rt.AgentRunner(); runner != nil {
		for _, run := range runner.RunningSessions() {
			add(run.SessionID)
		}
	}
	return ids
}

// stopSession signals the session's turn to stop and waits, bounded, until it has
// actually left. The two answers are different facts: signalled means the stop
// was delivered, stopped means nothing is running any more. A caller that
// reports only the first would claim success while the run is still writing.
func (rt *Runtime) stopSession(sessionID string) (signalled, stopped bool) {
	signalled = rt.cancelSessionRun(sessionID)
	deadline := time.Now().Add(sessionStopWait)
	for {
		if !rt.sessionBusy(sessionID) {
			return signalled, true
		}
		if time.Now().After(deadline) {
			return signalled, false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stopSessions signals every conversation first, then waits once for all of
// them, so a bulk delete does not pay the timeout per session.
func (rt *Runtime) stopSessions(ids []string) (signalled, stopped int) {
	seen := map[string]bool{}
	var clean []string
	for _, id := range ids {
		id = cleanRunSessionID(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
		if rt.cancelSessionRun(id) {
			signalled++
		}
	}
	deadline := time.Now().Add(sessionStopWait)
	for {
		busy := 0
		for _, id := range clean {
			if rt.sessionBusy(id) {
				busy++
			}
		}
		if busy == 0 {
			return signalled, len(clean)
		}
		if time.Now().After(deadline) {
			return signalled, len(clean) - busy
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sessionGone reports that the conversation row is no longer there, so the run
// that asks has nowhere left to write.
func (rt *Runtime) sessionGone(ctx context.Context, sessionID string) (bool, error) {
	exists, err := rt.Sessions().SessionExists(ctx, cleanRunSessionID(sessionID))
	if err != nil {
		return false, err
	}
	return !exists, nil
}

// forgetSession drops what a deleted conversation leaves outside its rows: a
// pause waiting for a decision, a checkpoint it could still resume, a background
// task it started, a note still queued for the model log.
func (rt *Runtime) forgetSession(ctx context.Context, sessionID string) {
	sessionID = cleanRunSessionID(sessionID)
	if sessionID == "" {
		return
	}
	if rt.pending != nil {
		rt.pending.DeleteBySession(sessionID)
	}
	if rt.approvals != nil {
		if _, err := rt.approvals.ExpirePendingForSession(ctx, sessionID); err != nil {
			applog.Session("forgetSession approvals id=%s err=%v", sessionID, err)
		}
	}
	if rt.cpStore != nil {
		if err := rt.cpStore.Delete(ctx, checkpoint.CheckpointIDForSession(sessionID)); err != nil {
			applog.Session("forgetSession checkpoint id=%s err=%v", sessionID, err)
		}
	}
	if rt.taskHub != nil {
		rt.taskHub.CancelBySession(sessionID)
	}
	if runner := rt.AgentRunner(); runner != nil {
		runner.ForgetSession(sessionID)
	}
}
