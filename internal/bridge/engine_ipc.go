package bridge

import (
	"context"
	"strings"
	"time"

	"agentgo/internal/applog"
	"agentgo/internal/config"
	"agentgo/internal/core"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
)

// EngineEventName is the Wails event carrying engine.Event payloads.
const EngineEventName = "engine:event"

const engineRunTimeout = 15 * time.Minute

// busyTurnMessage is what a caller is told when the conversation already has a
// turn in flight.
const busyTurnMessage = "该会话已有一轮任务在运行，请等待结束后再发送"

// Engines exposes the unified engine router (register more engines here).
func (s *AppService) Engines() *engine.Router { return s.rt.engineRouter }

// ListEngines returns registered engine ids.
func (s *AppService) ListEngines() []string { return s.rt.engineRouter.Engines() }

// ListActiveEngineRuns returns in-flight runs.
func (s *AppService) ListActiveEngineRuns() []engine.ActiveRun { return s.rt.engineRouter.Active() }

// CancelEngineRun cancels one run by id.
func (s *AppService) CancelEngineRun(runID string) map[string]any {
	return map[string]any{"success": s.rt.engineRouter.Cancel(strings.TrimSpace(runID))}
}

// CancelEngineSession cancels every active run of a session.
func (s *AppService) CancelEngineSession(sessionID string) map[string]any {
	n := s.rt.engineRouter.CancelSession(strings.TrimSpace(sessionID))
	return map[string]any{"success": true, "cancelled": n}
}

// wailsSink forwards engine events to the frontend (no-op when headless).
func (s *AppService) wailsSink() engine.EventSink {
	return engine.SinkFunc(func(ev engine.Event) {
		// Resumed segments retain their run identity, but start a new emitter.
		// Give desktop subscribers one monotonic sequence across all segments.
		ev.Seq = s.desktopEventSeq.Add(1)
		if s.eventsOn() {
			s.emit(EngineEventName, ev)
		}
	})
}

// RunEngine starts a run asynchronously. Progress is emitted on "engine:event"
// (status/token/tool_call/.../done). engineID may be empty for the default.
//
// A conversation runs one turn at a time: while one is in flight the second call
// is refused here, before a goroutine is started, so the caller learns at once
// instead of receiving a run id that never produces anything.
func (s *AppService) RunEngine(engineID, sessionID, input string, images []string) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	s.rt.RecordDesktopActivity()
	holder, busy := s.rt.turnGate.holder(sessionID)
	if !busy && s.rt.sessionBusy(sessionID) {
		busy = true // a resumed leg holds the session without the gate
	}
	if busy {
		applog.Stream("RunEngine session=%s refused: another turn is running", sessionID)
		return map[string]any{
			"success": false, "busy": true, "session_id": sessionID, "holder_run_id": holder,
			"error": busyTurnMessage,
		}
	}
	runID := s.rt.engineRouter.NewRunID()
	if s.rt.runTrack != nil {
		s.rt.runTrack.Begin(sessionID, "RunEngine")
	}
	go func() {
		res := s.runEngineTurn(context.Background(), engine.RunRequest{
			RunID: runID, Engine: strings.TrimSpace(engineID),
			SessionID: sessionID, Input: input, Images: images,
			UseSessionProject: true,
		}, s.wailsSink())
		if s.rt.runTrack != nil {
			phase := "done"
			if res.Error != "" {
				phase = "error"
			}
			s.rt.runTrack.Finish(sessionID, phase, res.Error)
		}
	}()
	return map[string]any{"success": true, "run_id": runID, "session_id": sessionID}
}

// RunEngineSync runs to completion and returns the result (headless/MCP use).
func (s *AppService) RunEngineSync(engineID, sessionID, input string, images []string, sink engine.EventSink) engine.RunResult {
	return s.runEngineTurn(context.Background(), engine.RunRequest{
		Engine: strings.TrimSpace(engineID), SessionID: strings.TrimSpace(sessionID),
		Input: input, Images: images,
	}, sink)
}

// observeTurnOutcome tells the proactive loop how a finished turn ended and
// gives it a chance to scan. A failure the caller caused by cancelling (the
// stop button) is not a failure of the agent and is not recorded as one. It is
// a no-op while the feature is off, and the scan it may start runs in the
// background: nothing here can slow or break the turn.
func (rt *Runtime) observeTurnOutcome(parent context.Context, req engine.RunRequest, res engine.RunResult) {
	if res.Error != "" && parent.Err() == nil {
		rt.ObserveTaskFailed(req.SessionID, req.RunID)
		if rt.ProactiveSettings().Enabled {
			rt.world().ApplyAgentEvent("turn_failed", req.SessionID, res.Error, storeNow())
		}
	}
	rt.ObserveTurnEnded(req.SessionID, req.RunID)
	var replyText strings.Builder
	for _, m := range res.Messages {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			if replyText.Len() > 0 {
				replyText.WriteString("\n")
			}
			replyText.WriteString(m.Content)
		}
	}
	rt.extractAndSyncOpenLoops(req.SessionID, req.RunID, req.Input, replyText.String())
	rt.proactiveMaybeScan()
}

// runEngineTurn preserves the desktop adapter's internal call surface.
func (s *AppService) runEngineTurn(parent context.Context, req engine.RunRequest, sink engine.EventSink) engine.RunResult {
	return s.rt.runEngineTurn(parent, req, sink)
}

// runEngineTurn is the shared turn boundary for native transports and engines.
// Completion is published only after the transcript and commit point are stored.
func (rt *Runtime) runEngineTurn(parent context.Context, req engine.RunRequest, sink engine.EventSink) engine.RunResult {
	if rt.engineRouter == nil {
		return engine.RunResult{Error: "engine router unavailable"}
	}
	if req.RunID == "" {
		req.RunID = rt.engineRouter.NewRunID()
	}
	// The atomic claim behind RunEngine's early answer: every transport (desktop,
	// gateway, ACP, IM) reaches this funnel, and only one turn per conversation
	// may run here. A second one is refused instead of sharing the session's
	// checkpoint and transcript with the first.
	end, holder, ok := rt.beginTurn(req.SessionID, req.RunID)
	if !ok {
		return rt.refuseBusyTurn(req, holder, sink)
	}
	defer end()
	// A turn is observed here, at the funnel every transport shares (desktop
	// IPC, the gateway, ACP, IM channels). Recording at one transport instead
	// misses the rest: the desktop's own path never reached the single call site
	// this used to have.
	if req.SessionID != "" {
		// One workspace at a time by default. An explicit req.Workspace is the
		// caller choosing the conversation's own project for this run; the
		// resolver verifies that against the stored binding before allowing it.
		projectRoot, err := rt.resolveTurnProject(req.SessionID, req.Workspace, req.UseSessionProject)
		if err != nil {
			return engine.RunResult{RunID: req.RunID, Error: err.Error()}
		}
		if projectRoot != "" {
			parent = governance.WithWorkspaceRoot(parent, projectRoot)
		}
		rt.ObserveUserAsked(req.SessionID, req.RunID, req.Input)
	}
	parent = governance.WithExecutionID(parent, req.RunID)
	ctx, cancel := context.WithTimeout(parent, engineRunTimeout)
	defer cancel()

	if r := rt.AgentRunner(); r != nil && r.Heartbeat() != nil {
		hb := r.Heartbeat()
		hb.SetIdle(false)
		defer hb.SetIdle(true)
	}

	// File the workspace under this turn first, so its id is stored with the user
	// message and reaches the client in the "started" event.
	ctx, req = rt.beginTurnCheckpoint(ctx, req)
	// Shadow mode is attached after the checkpoint, so its observation sees the
	// same "does this turn have a net" answer enforcement would.
	if config.ApproveShadow.On() {
		ctx = governance.WithShadow(ctx, governance.ShadowTurnNet)
	}
	ctx = transcriptOf(rt).Begin(ctx, req.SessionID, req.Input, req.Images)

	// Publish completion only after the transcript and commit point are stored.
	// A client can safely reload the session as soon as it receives done.
	started := time.Now()
	var completion []engine.Event
	forward := engine.SinkFunc(func(ev engine.Event) {
		if ev.Type == engine.EventDone {
			// How long the person waited, on the one protocol the clients read.
			// The legacy chat:done carried this; the transcript has no timestamps.
			if ev.Payload == nil {
				ev.Payload = map[string]any{}
			}
			ev.Payload["elapsed_ms"] = time.Since(started).Milliseconds()
		}
		if ev.Type == engine.EventDone || ev.Type == engine.EventApprovalRequest {
			completion = append(completion, ev)
			return
		}
		if sink != nil {
			sink.Emit(ev)
		}
	})
	res := rt.engineRouter.Run(ctx, req, core.LogRunEvents(rt.Sessions(), req.SessionID, forward))

	if req.SessionID != "" {
		// The conversation may have been deleted while this turn ran. Its rows are
		// gone, so finishing the turn would only write run events and memory facts
		// nobody can open again.
		if gone, err := rt.sessionGone(ctx, req.SessionID); err == nil && gone {
			applog.Stream("engine run=%s session=%s deleted; dropping the completed turn", res.RunID, req.SessionID)
		} else {
			reply := make([]core.Message, 0, len(res.Messages))
			for _, m := range res.Messages {
				reply = append(reply, core.Message{
					Role: m.Role, Content: m.Content, Type: m.Type,
					ApprovalID: m.ApprovalID, ToolName: m.ToolName, Arguments: m.Arguments, Status: m.Status,
					Patch: filePatchOf(m.Patch),
				})
			}
			transcriptOf(rt).Finish(req.SessionID, reply)
			// Commit point: only now is the transcript complete for this run.
			rt.commitRunWith(req.SessionID, res.RunID, res, nil)
			rt.observeTurnOutcome(parent, req, res)
		}
	}
	if sink != nil {
		for _, ev := range completion {
			sink.Emit(ev)
		}
	}
	applog.Stream("engine run=%s engine=%s session=%s msgs=%d err=%q",
		res.RunID, res.Engine, req.SessionID, len(res.Messages), res.Error)
	return res
}

// refuseBusyTurn answers a turn that was not started because the conversation
// already has one. The refusal is reported on the event stream too, so a client
// waiting for done is not left waiting. Nothing is persisted: no turn happened.
func (rt *Runtime) refuseBusyTurn(req engine.RunRequest, holder string, sink engine.EventSink) engine.RunResult {
	applog.Stream("engine run=%s session=%s refused: %s is already running", req.RunID, req.SessionID, holder)
	res := engine.RunResult{RunID: req.RunID, Engine: req.Engine, Error: busyTurnMessage, Reason: "busy"}
	if sink != nil {
		sink.Emit(engine.Event{
			RunID: req.RunID, SessionID: req.SessionID, Engine: req.Engine,
			Type: engine.EventDone, At: time.Now(),
			Payload: map[string]any{
				"error": busyTurnMessage, "reason": "busy", "holder_run_id": holder,
			},
		})
	}
	return res
}
