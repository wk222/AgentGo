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
func (s *AppService) RunEngine(engineID, sessionID, input string, images []string) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	runID := s.rt.engineRouter.NewRunID()
	if s.rt.runTrack != nil {
		s.rt.runTrack.Begin(sessionID, "RunEngine")
	}
	go func() {
		res := s.runEngineTurn(context.Background(), engine.RunRequest{
			RunID: runID, Engine: strings.TrimSpace(engineID),
			SessionID: sessionID, Input: input, Images: images,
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
	parent = governance.WithExecutionID(parent, req.RunID)
	ctx, cancel := context.WithTimeout(parent, engineRunTimeout)
	defer cancel()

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
	var completion []engine.Event
	forward := engine.SinkFunc(func(ev engine.Event) {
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
		reply := make([]core.Message, 0, len(res.Messages))
		for _, m := range res.Messages {
			reply = append(reply, core.Message{
				Role: m.Role, Content: m.Content, Type: m.Type,
				ApprovalID: m.ApprovalID, ToolName: m.ToolName, Arguments: m.Arguments, Status: m.Status,
			})
		}
		transcriptOf(rt).Finish(req.SessionID, reply)
		// Commit point: only now is the transcript complete for this run.
		rt.commitRunWith(req.SessionID, res.RunID, res, nil)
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
