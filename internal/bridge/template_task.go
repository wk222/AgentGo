package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/scheduler"
	"agentgo/internal/taskhub"
)

// runTemplateTask is the deterministic half of the scheduler: a template job
// fires and the team gets exactly the graph the template freezes — no agent
// re-plans it, no prompt is interpreted, the variables are the ones stored in
// the job and the date ones render at fire time. The run still opens a real
// conversation so the person can watch the team work and answer approvals.
func (r *Runtime) runTemplateTask(ctx context.Context, t taskhub.Task, emit func(taskhub.Event), runner *agent.Runner, llm agent.LLMSettings) {
	var payload struct {
		Template    string            `json:"template"`
		Vars        map[string]string `json:"vars"`
		Late        bool              `json:"late"`
		ScheduledFor int64             `json:"scheduled_for"`
	}
	if err := json.Unmarshal([]byte(t.Input), &payload); err != nil || payload.Template == "" {
		r.templateTaskFail(ctx, t, emit, "", "定时模板任务的载荷损坏，没有执行")
		return
	}

	sid := t.SessionID
	if sid == "" && r.Sessions() != nil {
		if s, err := r.Sessions().Create(ctx, "⏰ 模板:"+payload.Template); err == nil {
			sid = s.ID
		}
	}
	head := fmt.Sprintf("⏰ 定时模板触发：「%s」直接实例化交给团队（不经过重新规划）", payload.Template)
	if payload.Late && payload.ScheduledFor > 0 {
		when := time.Unix(payload.ScheduledFor, 0).Format("2006-01-02 15:04")
		head += fmt.Sprintf("\n（这次原定 %s 执行，因程序未运行或电脑休眠延后到现在补跑；日期变量按现在取值。）", when)
	}
	if sid != "" {
		transcriptOf(r).NoteAs(sid, "system", head, map[string]any{"source": t.Kind, "task_id": t.ID})
	}

	rep, _, err := runner.RunTemplateGraph(ctx, llm, sid, payload.Template, payload.Vars, "")
	if err != nil {
		r.templateTaskFail(ctx, t, emit, sid, err.Error())
		return
	}
	text := agent.GraphReportText(rep)
	if sid != "" {
		transcriptOf(r).NoteAs(sid, "system", "📋 模板「"+payload.Template+"」执行结果：\n\n"+text, map[string]any{"source": t.Kind, "task_id": t.ID})
	}
	b, _ := json.Marshal(map[string]string{"result": text})
	emit(taskhub.Event{Type: taskhub.EventDone, Payload: string(b)})
}

// templateTaskFail surfaces a failed deterministic run every way it can be
// seen: the task event log, the conversation (when there is one), and the
// attention rail — a silent failure is a promise the user thinks is kept.
func (r *Runtime) templateTaskFail(ctx context.Context, t taskhub.Task, emit func(taskhub.Event), sid, msg string) {
	if sid != "" {
		transcriptOf(r).NoteAs(sid, "system", "⚠️ 定时模板执行失败："+msg, map[string]any{"source": t.Kind, "task_id": t.ID})
	}
	r.RouteAttention(AttentionEvent{
		Source:    t.Kind,
		Category:  "task_result",
		Title:     "定时模板执行失败",
		Body:      msg,
		SessionID: sid,
		TaskID:    t.ID,
		Priority:  "high",
	})
	b, _ := json.Marshal(map[string]string{"error": msg})
	emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
}

// wireTemplateScheduler connects run_task_graph's schedule parameter to the
// real scheduler. The job keeps template+vars in its own row: a fire months
// later runs exactly what was registered, unaffected by later edits of the
// prompt or the session it came from.
func (r *Runtime) wireTemplateScheduler() {
	agent.SetTemplateScheduleHandler(func(template, spec string, vars map[string]string, originSession string) (string, error) {
		if r.sched == nil {
			return "", fmt.Errorf("这个环境没有可用的调度器")
		}
		title := "模板:" + template
		prompt := fmt.Sprintf("定时执行团队模板「%s」（确定性实例化，不经过重新规划）", template)
		job, err := r.sched.CreateWith(scheduler.CreateOptions{
			Title: title, Spec: spec, Prompt: prompt,
			SessionID: "", Origin: originSession,
			Template: template, Vars: vars,
		})
		if err != nil {
			return "", err
		}
		when := time.Unix(job.NextRunAt, 0).Format("2006-01-02 15:04")
		return fmt.Sprintf("已登记定时执行：模板「%s」，%s，下次执行 %s。到点直接实例化交给团队（日期按当时取值），不经过重新规划；用 schedule_task 的 list 能看到它、delete 能取消。", template, job.Spec, when), nil
	})
}
