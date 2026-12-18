package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/taskhub"
)

// A background run that stops for approval must leave something the person can act on: the pause filed in the
// task's conversation, a line saying so, and a task that finishes as "waiting" rather than as an answer.
func TestBackgroundTaskThatStopsForApprovalIsFiledInItsConversation(t *testing.T) {
	g := newMemberRig(t)
	rt := g.s.rt
	var events []taskhub.Event
	emit := func(e taskhub.Event) { events = append(events, e) }
	p := &agent.PendingApproval{ApprovalID: "bg-appr", InterruptID: "bg-int", ToolName: "execute_bash", Arguments: `{"command":"echo hi"}`}

	err := rt.pauseTaskForApproval(taskhub.Task{ID: "task-1", Kind: "cron", Input: "每天整理日志"}, g.parent, p, emit)
	if err != nil {
		t.Fatalf("a task waiting for the person is not a failure: %v", err)
	}
	pr, ok := rt.pending.Take("bg-appr")
	if !ok || pr.SessionID != g.parent || pr.ToolName != "execute_bash" || pr.InterruptID != "bg-int" || pr.UserText != "每天整理日志" {
		t.Fatalf("the pause must be filed under the task's conversation so approving can resume it: %+v ok=%v", pr, ok)
	}
	if len(events) != 1 || events[0].Type != taskhub.EventDone {
		t.Fatalf("the task must finish as waiting: %+v", events)
	}
	var done map[string]any
	if err := json.Unmarshal([]byte(events[0].Payload), &done); err != nil || done["pending_approval"] != "bg-appr" {
		t.Fatalf("the finish event must say what it waits for: %s", events[0].Payload)
	}
	if !strings.Contains(g.managerSaid(t), "后台任务停在了需要你批准的操作上：execute_bash") {
		t.Errorf("the conversation must say the task is waiting:\n%s", g.managerSaid(t))
	}
}

func TestBackgroundTaskWithoutAConversationFailsLoudlyInsteadOfVanishing(t *testing.T) {
	g := newMemberRig(t)
	var events []taskhub.Event
	err := g.s.rt.pauseTaskForApproval(taskhub.Task{ID: "task-2", Kind: "manual"}, "",
		&agent.PendingApproval{ApprovalID: "x", ToolName: "execute_bash"}, func(e taskhub.Event) { events = append(events, e) })
	if err == nil || !strings.Contains(err.Error(), "没有所属的对话") {
		t.Fatalf("err = %v", err)
	}
	if len(events) != 1 || events[0].Type != taskhub.EventError {
		t.Fatalf("events = %+v", events)
	}
	if _, ok := g.s.rt.pending.Take("x"); ok {
		t.Error("nothing can resume a run with no conversation, so nothing must be filed")
	}
}
