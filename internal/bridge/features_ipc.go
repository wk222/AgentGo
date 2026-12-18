package bridge

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/engine"
	"agentgo/internal/interactive"
	"agentgo/internal/taskhub"
	"agentgo/internal/workflow"
)

// --- Background tasks (SSE-style via Wails task:event) ---

func (s *AppService) StartBackgroundTask(kind, sessionID, input string) map[string]any {
	if s.rt.taskHub == nil {
		return map[string]any{"success": false, "error": "task hub unavailable"}
	}
	t, err := s.rt.taskHub.Start(kind, sessionID, input)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "task": t}
}

func (s *AppService) ListBackgroundTasks(limit int) []taskhub.Task {
	if s.rt.taskHub == nil {
		return nil
	}
	list, _ := s.rt.taskHub.List(limit)
	return list
}

// SubscribeTaskEvents replays events after_seq then relies on live task:event emissions.
func (s *AppService) SubscribeTaskEvents(taskID string, afterSeq int64) []taskhub.Event {
	if s.rt.taskHub == nil {
		return nil
	}
	events, _ := s.rt.taskHub.EventsSince(taskID, afterSeq)
	return events
}

// --- Scheduler ---

func (s *AppService) CreateScheduledJob(title, spec, prompt, sessionID string) map[string]any {
	if s.rt.sched == nil {
		return map[string]any{"success": false, "error": "scheduler unavailable"}
	}
	j, err := s.rt.sched.Create(title, spec, prompt, sessionID)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "job": j}
}

func (s *AppService) ListScheduledJobs() []map[string]any {
	if s.rt.sched == nil {
		return nil
	}
	jobs, _ := s.rt.sched.List()
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		status, failure := s.rt.jobOutcome(j)
		out = append(out, map[string]any{
			"id": j.ID, "title": j.Title, "spec": j.Spec, "prompt": j.Prompt,
			"session_id": j.SessionID, "next_run_at": j.NextRunAt,
			"interval_sec": j.IntervalSec, "enabled": j.Enabled,
			"last_run_at": j.LastRunAt, "created_at": j.CreatedAt,
			"kind": j.Kind, "tz": j.TZ, "fire_count": j.FireCount, "origin": j.Origin,
			"held_until": j.HeldUntil, "last_status": status, "last_error": failure,
		})
	}
	return out
}

func (s *AppService) ToggleScheduledJob(id string, enabled bool) map[string]any {
	if s.rt.sched == nil {
		return map[string]any{"success": false, "error": "scheduler unavailable"}
	}
	err := s.rt.sched.SetEnabled(strings.TrimSpace(id), enabled)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "enabled": enabled}
}

func (s *AppService) TriggerScheduledJobNow(id string) map[string]any {
	if s.rt.sched == nil || s.rt.taskHub == nil {
		return map[string]any{"success": false, "error": "scheduler or taskhub unavailable"}
	}
	j, err := s.rt.sched.Get(strings.TrimSpace(id))
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	t, err := s.rt.taskHub.Start("cron", j.SessionID, j.Prompt)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	_ = s.rt.sched.MarkRan(j.ID)
	_ = s.rt.sched.NoteTask(j.ID, t.ID)
	return map[string]any{"success": true, "task": t}
}

func (s *AppService) DeleteScheduledJob(id string) map[string]any {
	if s.rt.sched == nil {
		return map[string]any{"success": false}
	}
	return map[string]any{"success": s.rt.sched.Delete(id) == nil}
}

// GetRuntimeThreadOverview aggregates active sessions, engine runs, goroutines, and terminals.
func (s *AppService) GetRuntimeThreadOverview() map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	activeAgentRuns := 0
	if r := s.rt.AgentRunner(); r != nil {
		activeAgentRuns = r.ActiveRuns()
	}

	var engineRuns []engine.ActiveRun
	if s.rt.engineRouter != nil {
		engineRuns = s.rt.engineRouter.Active()
	}

	var tracked []map[string]any
	if s.rt.runTrack != nil {
		tracked = s.rt.runTrack.ListAll()
	}

	// Enrich tracked runs with session titles and running state
	titleBySession := map[string]string{}
	if s.rt.Sessions() != nil {
		if list, err := s.rt.Sessions().List(context.Background(), 100); err == nil {
			for _, sess := range list {
				titleBySession[sess.ID] = sess.Title
			}
		}
	}
	for _, tr := range tracked {
		sid, _ := tr["session_id"].(string)
		if t := titleBySession[sid]; t != "" {
			tr["session_title"] = t
		}
		if r := s.rt.AgentRunner(); r != nil && sid != "" {
			tr["is_running"] = r.IsSessionRunning(sid)
		}
	}

	return map[string]any{
		"goroutines":        runtime.NumGoroutine(),
		"alloc_mb":          float64(mem.Alloc) / 1024.0 / 1024.0,
		"sys_mb":            float64(mem.Sys) / 1024.0 / 1024.0,
		"active_agent_runs": activeAgentRuns,
		"engine_runs":       engineRuns,
		"tracked_runs":      tracked,
		"terminals":         s.TerminalList(),
	}
}

func (s *AppService) ClearFinishedTrackedRuns() map[string]any {
	if s.rt.runTrack == nil {
		return map[string]any{"success": false}
	}
	n := s.rt.runTrack.ClearFinished()
	return map[string]any{"success": true, "cleared": n}
}

// --- Interactive ask_user ---

func (s *AppService) AnswerQuestion(interruptID, answerJSON string) map[string]any {
	return s.AnswerQuestionTap(interruptID, answerJSON, nil)
}

// AnswerQuestionTap answers like AnswerQuestion and streams the continued run's
// events (tool calls, tokens) to tap, for callers without the desktop event bus.
func (s *AppService) AnswerQuestionTap(interruptID, answerJSON string, tap engine.EventSink) map[string]any {
	ctx := context.Background()
	runner := s.rt.AgentRunner()
	if runner == nil {
		return map[string]any{"success": false, "error": "runner unavailable"}
	}
	cfg := s.rt.LLMConfig()
	llm := cfg.agentSettings()
	p, ok := s.rt.pending.Get(interruptID)
	if !ok {
		p, ok = s.rt.pending.Get("interrupt:" + interruptID)
	}
	if ok && p.ResumeKind == agent.ResumeKindSubagent {
		return s.answerSubagentQuestion(ctx, p, answerJSON)
	}
	sessionID := ""
	if ok {
		sessionID = p.SessionID
	}
	if tap != nil {
		live, _ := engine.ResumeEmitter(tap, "", sessionID, EinoEngineID) // no finish: the caller owns the turn's end
		ctx = bindEngineObservers(ctx, live)
	}
	res, err := runner.ResumeInterrupt(ctx, llm, sessionID, interruptID, answerJSON)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	s.rt.pending.Delete(interruptID)
	if res.Content != "" && sessionID != "" {
		_, _ = s.rt.Sessions().AppendMessage(ctx, sessionID, "assistant", res.Content, "text", nil)
	}
	out := map[string]any{"success": true, "content": res.Content}
	if res.PendingApproval != nil {
		out["pending"] = res.PendingApproval
		// The run stopped again (for an approval or another question). Register it
		// like any pause, or nothing could ever resume it.
		msg := s.registerPending(sessionID, "", res.PendingApproval)
		out["message"] = msg
		if sessionID != "" {
			s.persistResumedMessage(sessionID, msg)
		}
	}
	return out
}

// --- Skills ---

func (s *AppService) ListSkills() []map[string]any {
	if s.rt.skillLoader == nil {
		return s.ListCapabilities("skill")
	}
	list := s.rt.skillLoader.Reload()
	out := make([]map[string]any, 0, len(list))
	for _, sk := range list {
		// A skill that says user_invocable: false is not something a person picks; it stays
		// loadable by id, so it is left out of the list rather than removed.
		if !sk.UserMayInvoke() {
			continue
		}
		s.rt.CapabilityBus().Register("skill", sk.Name, sk.Scope, map[string]string{"path": sk.Path})
		row := map[string]any{
			"id": sk.ID, "name": sk.Name, "description": sk.Description, "path": sk.Path, "scope": sk.Scope,
		}
		if len(sk.Models) > 0 {
			row["models"] = sk.Models
		}
		if sk.DisableModelInvocation {
			row["disable_model_invocation"] = true
		}
		out = append(out, row)
	}
	return out
}

func (s *AppService) GetSkillContext(skillIDs []string) string {
	if s.rt.skillLoader == nil {
		return ""
	}
	return s.rt.skillLoader.ContextBlock(skillIDs)
}

// --- Workflows (Coze-style list + run) ---

func (s *AppService) ListWorkflows() []workflow.Definition {
	if s.rt.wfStore == nil {
		return nil
	}
	list, _ := s.rt.wfStore.List()
	return list
}

func (s *AppService) SaveWorkflow(def workflow.Definition) map[string]any {
	if s.rt.wfStore == nil {
		return map[string]any{"success": false}
	}
	if err := s.rt.wfStore.Save(def); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	_ = s.rt.SyncWorkflowTools()
	return map[string]any{"success": true, "id": def.ID}
}

func (s *AppService) RunWorkflow(workflowID, input string) map[string]any {
	if s.rt.wfExec == nil {
		return map[string]any{"success": false, "error": "workflow executor unavailable"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := s.rt.wfExec(ctx, workflowID, input)
	if err != nil {
		if ie, ok := workflow.AsInterrupt(err); ok {
			return s.rt.workflowInterruptResponse(workflowID, ie)
		}
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "output": out}
}

// ResumeWorkflow continues a checkpointed PyFlow run (Eino compose.ResumeWithData).
func (s *AppService) ResumeWorkflow(workflowID, checkPointID, interruptID, resumeJSON string) map[string]any {
	if s.rt.wfResume == nil {
		return map[string]any{"success": false, "error": "workflow resume unavailable"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := s.rt.wfResume(ctx, workflowID, checkPointID, interruptID, resumeJSON)
	if err != nil {
		if ie, ok := workflow.AsInterrupt(err); ok {
			return s.rt.workflowInterruptResponse(workflowID, ie)
		}
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "output": out}
}

// ListWorkflowLineage returns every pause recorded for a run's checkpoint,
// oldest first, so an earlier pause can be picked for a time travel.
func (s *AppService) ListWorkflowLineage(checkPointID string) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entries, err := s.rt.workflowLineage(ctx, checkPointID)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "entries": entries}
}

// ResumeWorkflowFromGeneration continues a paused run from an earlier pause
// instead of its latest one. Progress lands in the run's own checkpoint again,
// so the generation it came from stays as it was.
func (s *AppService) ResumeWorkflowFromGeneration(workflowID, checkPointID string, generation int, resumeJSON string) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := s.rt.resumeWorkflowFromGeneration(ctx, workflowID, checkPointID, generation, resumeJSON)
	if err != nil {
		if ie, ok := workflow.AsInterrupt(err); ok {
			return s.rt.workflowInterruptResponse(workflowID, ie)
		}
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "output": out}
}

// CreateAdminDurableTask enqueues a multi-step admin background goal.
func (s *AppService) CreateAdminDurableTask(goal string) map[string]any {
	ctx := context.Background()
	task, err := s.rt.CreateAdminDurableTask(ctx, strings.TrimSpace(goal))
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{
		"success": true,
		"id":      task.ID, "goal": task.Goal, "steps": task.Steps, "status": task.Status,
	}
}

// SetSessionMode sets PyBot ModeProfile × ExecutionCanvas for the ADK runner.
func (s *AppService) SetSessionMode(profile, canvas string) map[string]any {
	if r := s.rt.AgentRunner(); r != nil {
		r.SetSessionMode(agent.ParseSessionMode(profile, canvas))
	}
	sm := agent.DefaultSessionMode()
	if r := s.rt.AgentRunner(); r != nil {
		sm = r.SessionMode()
	}
	return map[string]any{
		"success":        true,
		"profile":        string(sm.Profile),
		"canvas":         string(sm.Canvas),
		"harness":        sm.Harness().ID,
		"max_iterations": sm.MaxIterations(),
	}
}

// SetSessionModeForSession sets ModeProfile x ExecutionCanvas for one chat session.
func (s *AppService) SetSessionModeForSession(sessionID, profile, canvas string) map[string]any {
	sm := agent.ParseSessionMode(profile, canvas)
	if r := s.rt.AgentRunner(); r != nil {
		r.SetSessionModeForSession(sessionID, sm)
		sm = r.SessionModeForSession(sessionID)
	}
	return map[string]any{
		"success":        true,
		"session_id":     sessionID,
		"profile":        string(sm.Profile),
		"canvas":         string(sm.Canvas),
		"harness":        sm.Harness().ID,
		"max_iterations": sm.MaxIterations(),
	}
}

// GetSessionModeForSession returns the effective mode for one chat session.
func (s *AppService) GetSessionModeForSession(sessionID string) map[string]any {
	sm := agent.DefaultSessionMode()
	if r := s.rt.AgentRunner(); r != nil {
		sm = r.SessionModeForSession(sessionID)
	}
	return map[string]any{
		"success":        true,
		"session_id":     sessionID,
		"profile":        string(sm.Profile),
		"canvas":         string(sm.Canvas),
		"harness":        sm.Harness().ID,
		"max_iterations": sm.MaxIterations(),
	}
}

// SetAgenticMode is deprecated and always returns false.
func (s *AppService) SetAgenticMode(enabled bool) map[string]any {
	return map[string]any{"success": true, "agentic": false}
}

func (s *AppService) GetFeatureFlags() map[string]any {
	agentic := false
	sm := agent.EnvSessionMode()
	if r := s.rt.AgentRunner(); r != nil {
		sm = r.SessionMode()
	}
	turnLoop := false
	reductionTrunc := false
	if r := s.rt.AgentRunner(); r != nil {
		reductionTrunc = agent.ReductionTruncationEnabled()
	}
	return map[string]any{
		"background_tasks":    s.rt.taskHub != nil,
		"scheduler":           s.rt.sched != nil,
		"skills_loader":       s.rt.skillLoader != nil,
		"workflow_store":      s.rt.wfStore != nil,
		"agentic_message":     agentic,
		"http_sse_gateway":    s.rt.gatewaySrv != nil,
		"dynamic_python":      true,
		"mode_profile":        string(sm.Profile),
		"execution_canvas":    string(sm.Canvas),
		"enable_subagent":     sm.EnableSubagent(),
		"distill_hours":       sm.DistillIntervalHours(),
		"agentsmd_mw":         agent.EinoAgentsMDEnabled(),
		"eino_skill_mw":       agent.EinoSkillMWEnabled(),
		"turn_loop":           turnLoop,
		"reduction_trunc":     reductionTrunc,
		"workflow_graph_tool": workflow.GraphToolEnabled(),
	}
}

// PushTurnInput is deprecated because the TurnLoop has been removed.
func (s *AppService) PushTurnInput(sessionID, text string, preempt bool) map[string]any {
	return map[string]any{"success": false, "error": "turn loop is deprecated, please use standard chat endpoints"}
}

// CancelAgentRun stops the in-flight ADK agent for a session (immediate cancel).
func (s *AppService) CancelAgentRun(sessionID string) map[string]any {
	if s.rt.runTrack != nil {
		s.rt.runTrack.Finish(sessionID, "cancelled", "")
	}
	return map[string]any{"success": s.rt.cancelSessionRun(sessionID)}
}

// StopSession is the desktop stop button's compatibility endpoint. It cancels
// the active ADK run.
func (s *AppService) StopSession(sessionID string) map[string]any {
	if s.rt.runTrack != nil {
		s.rt.runTrack.Finish(sessionID, "cancelled", "")
	}
	return map[string]any{"success": true, "cancelled": s.rt.cancelSessionRun(sessionID)}
}

// StopTurnLoop stops the long-lived session loop (deprecated).
func (s *AppService) StopTurnLoop(sessionID string) map[string]any {
	return map[string]any{"success": true}
}

// emitQuestion forwards ask_user interrupt to UI.
func (s *AppService) emitQuestion(q *interactive.QuestionPayload, interruptID, sessionID string) {
	if !s.eventsOn() || q == nil {
		return
	}
	b, _ := json.Marshal(q)
	payload := map[string]any{
		"interrupt_id": interruptID,
		"question":     json.RawMessage(b),
	}
	if sessionID != "" {
		payload["session_id"] = sessionID
	}
	s.emit("ask:pending", payload)
}
