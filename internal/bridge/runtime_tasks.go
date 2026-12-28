package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/governance"
	"agentgo/internal/matrixcore"
	"agentgo/internal/taskhub"
)

func (r *Runtime) runBackgroundTask(ctx context.Context, t taskhub.Task, emit func(taskhub.Event)) error {
	// A task filed under another project normally works in the wrong folder.
	// Manual starts are the explicit exception: a person can run one in a known
	// project without moving the app's active workspace.
	projectRoot, err := r.authorizeTaskProject(t)
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
		return err
	}
	if projectRoot != "" {
		ctx = governance.WithWorkspaceRoot(ctx, projectRoot)
	}
	ctx = agent.WithDeniedTools(ctx, t.DenyTools...)
	// The autonomous wake-up kinds pass the same kernel gate as capability
	// events — one run per session, a bounded chain, a ledger line — only when
	// the matrix family is on. "swarm" and manual starts stay ungated: a person
	// asked for those.
	if wakeKinds[t.Kind] && agent.MatrixAutoFollowupEnabled() {
		gated, release, err := r.admitAutonomousWake(ctx, t)
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
			return err
		}
		if release != nil {
			ctx = gated
			defer release()
		}
	}
	emit(taskhub.Event{Type: taskhub.EventStatus, Payload: `{"status":"running"}`})
	cfg := r.LLMConfig()
	runner := r.AgentRunner()
	if runner == nil || cfg.APIKey == "" {
		emit(taskhub.Event{Type: taskhub.EventError, Payload: `{"error":"LLM not configured"}`})
		return nil
	}
	llm := cfg.agentSettings()
	if t.Kind == "swarm" {
		var payload struct {
			Topic        string `json:"topic"`
			AgentIDsJSON string `json:"agent_ids_json"`
		}
		_ = json.Unmarshal([]byte(t.Input), &payload)
		var ids []string
		if payload.AgentIDsJSON != "" {
			_ = json.Unmarshal([]byte(payload.AgentIDsJSON), &ids)
		}
		out, err := runner.RunSwarm(ctx, llm, t.SessionID, agent.SwarmRequest{Topic: payload.Topic, AgentIDs: ids})
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
			return err
		}
		b, _ := json.Marshal(map[string]string{"result": out})
		emit(taskhub.Event{Type: taskhub.EventDone, Payload: string(b)})
		return nil
	}
	if t.Kind == "cron-template" {
		r.runTemplateTask(ctx, t, emit, runner, llm)
		return nil
	}
	// A trigger wake-up happens inside a real conversation: record the event and the agent's reply in
	// that session so the user sees them in the chat history, not only in the task event log.
	sid := t.SessionID
	if t.Kind == "cron" && sid == "" && r.Sessions() != nil {
		// A scheduled job with no conversation of its own opens a fresh one on every run.
		if s, err := r.Sessions().Create(ctx, "⏰ "+scheduledTitle(t.Input)); err == nil {
			sid = s.ID
		}
	}
	persist := (t.Kind == "trigger" || t.Kind == "wake" || t.Kind == "cron") && sid != "" && r.Sessions() != nil
	if persist {
		head := "⏰ 事件触发，正在唤醒智能体…"
		switch t.Kind {
		case "wake":
			head = "⏰ 有新的结果或消息，正在唤醒智能体…"
		case "cron":
			head = "⏰ 定时任务触发"
		}
		// Through the transcript, so the wake-up is part of the model's history too.
		transcriptOf(r).NoteAs(sid, "system", head+"\n\n"+t.Input, map[string]any{"source": t.Kind, "task_id": t.ID})
	}
	var full string
	res, err := runner.GenerateStream(ctx, llm, sid, t.Input, nil, func(delta string) {
		full += delta
		b, _ := json.Marshal(map[string]string{"delta": delta})
		emit(taskhub.Event{Type: taskhub.EventChunk, Payload: string(b)})
	})

	if err != nil {
		if persist {
			msg := "唤醒后执行失败: " + err.Error()
			if ctx.Err() != nil {
				msg = "这次唤醒被你停止了。"
			}
			// The failed run left no answer behind, so this line goes through the
			// transcript to reach the model as well as the person.
			transcriptOf(r).Note(sid, msg, map[string]any{"source": t.Kind, "task_id": t.ID})
		}
		if ctx.Err() == nil && wakeKinds[t.Kind] {
			if r.ProactiveSettings().WorkspaceSignals {
				r.ObserveWorkspaceSignal(sid, t.ID, t.Kind+"_failed", err.Error(), nil)
			}
			if r.ProactiveSettings().Enabled {
				r.world().ApplyAgentEvent(t.Kind+"_failed", sid, err.Error(), storeNow())
			}
			r.RouteAttention(AttentionEvent{
				Source:    t.Kind,
				Category:  "task_result",
				Title:     fmt.Sprintf("后台任务失败 (%s)", scheduledTitle(t.Input)),
				Body:      err.Error(),
				SessionID: sid,
				TaskID:    t.ID,
				Priority:  "high",
			})
		}
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
		return err
	}
	answer := full
	if res != nil && strings.TrimSpace(res.Content) != "" {
		answer = res.Content
	}
	if persist && strings.TrimSpace(answer) != "" {
		// UI projection only: the run itself already stored this answer in the
		// model's own log, so writing it there again would replay it twice.
		_, _ = r.Sessions().AppendMessage(context.Background(), sid, "assistant", answer, "text", map[string]any{"source": t.Kind, "task_id": t.ID})
		if t.Kind == "wake" {
			r.showWakeAnswer(sid, answer)
		}
	}
	if res != nil && res.PendingApproval != nil {
		return r.pauseTaskForApproval(t, sid, res.PendingApproval, emit)
	}
	if (t.Kind == "cron" || t.Kind == "trigger") && strings.TrimSpace(answer) != "" {
		if r.ProactiveSettings().WorkspaceSignals {
			r.ObserveWorkspaceSignal(sid, t.ID, t.Kind+"_done", answer, nil)
		}
		if r.ProactiveSettings().Enabled {
			r.world().ApplyExternalSignal(t.Kind+"_done", t.Kind, scheduledTitle(t.Input), answer, false, storeNow())
		}
		r.RouteAttention(AttentionEvent{
			Source:    t.Kind,
			Category:  "task_result",
			Title:     scheduledTitle(t.Input),
			Body:      answer,
			SessionID: sid,
			TaskID:    t.ID,
			Priority:  "normal",
		})
	}
	b, _ := json.Marshal(map[string]string{"result": full})
	emit(taskhub.Event{Type: taskhub.EventDone, Payload: string(b)})
	return nil
}

// wakeKinds are the taskhub kinds nobody asked for right now: a schedule tick,
// a trigger firing, a background result landing. "swarm" and manual starts are
// missing on purpose: a person asked for those.
var wakeKinds = map[string]bool{"cron": true, "trigger": true, "wake": true}

// admitAutonomousWake runs one wake-up through the kernel: one run per
// session, a bounded chain, a ledger line. The origin is per instance — a new
// root every tick — so the budget bounds one episode's cascade, not the
// schedule itself. The returned context carries the chain, so whatever the run
// publishes is stamped with it and counts against the same budget.
func (r *Runtime) admitAutonomousWake(ctx context.Context, t taskhub.Task) (context.Context, func(), error) {
	k := r.matrixKernelFor()
	root := matrixcore.Identity(matrixcore.Event{
		Type: t.Kind, Source: t.ID, SessionID: t.SessionID,
		Payload: map[string]string{"tick": fmt.Sprint(time.Now().UnixNano())},
	})
	o := matrixcore.Origin{RootID: root, Depth: 0}
	ticket, err := k.Admit(t.SessionID, o)
	if err != nil {
		k.RecordRefusal(o, t.Kind, t.ID, t.SessionID, err)
		return ctx, nil, err
	}
	_ = k.Ledger().Append(matrixcore.Record{
		EventID: root, RootID: root,
		EventType: t.Kind, Source: t.ID, SessionID: t.SessionID,
		Tier: t.Kind, Outcome: matrixcore.OutcomeRan,
		Extra: map[string]string{"input": truncateRunes(t.Input, 80)},
	})
	ctx = matrixcore.WithOrigin(ctx, o.Next())
	ctx = r.withChainTokenObserver(ctx, o.RootID)
	return ctx, ticket.Release, nil
}

// truncateRunes keeps one ledger line readable without storing a whole prompt
// in it.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// reportStall tells the user about a session the watchdog gave up on. It is
// written into the conversation, so it is there whenever the user comes back —
// and into the model's log, so the next turn knows the run was abandoned.
func (r *Runtime) reportStall(a agent.WatchdogAction) {
	log.Printf("[watchdog] session %s stopped for good: %s", a.SessionID, a.Text)
	if r.Sessions() == nil || a.SessionID == "" {
		return
	}
	transcriptOf(r).NoteAs(a.SessionID, "system", "⚠️ "+a.Text, map[string]any{"source": "watchdog"})
}
