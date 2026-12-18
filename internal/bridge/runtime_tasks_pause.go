package bridge

import (
	"encoding/json"
	"fmt"

	"agentgo/internal/agent"
	"agentgo/internal/taskhub"
)

// pauseTaskForApproval is how a background run (a schedule tick, a trigger, a wake-up, a manual task) ends when
// its agent stopped for the person. Nobody is waiting on the answer, so the stop is filed like any other pause of
// the task's conversation — the approval card appears there and in the pending list, the person is told — and the
// task finishes as "waiting", not as an answer. Approving continues the run through the normal resume path.
// A task with no conversation of its own has nowhere to file the pause and nothing to resume, so it fails loudly.
func (r *Runtime) pauseTaskForApproval(t taskhub.Task, sessionID string, p *agent.PendingApproval, emit func(taskhub.Event)) error {
	if sessionID == "" {
		err := fmt.Errorf("后台任务停在了需要批准的操作上（%s），但它没有所属的对话，没有地方可以批准", p.ToolName)
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		emit(taskhub.Event{Type: taskhub.EventError, Payload: string(b)})
		return err
	}
	r.appService().registerPending(sessionID, t.Input, p)
	approvalID, _ := pendingKeys(p)
	transcriptOf(r).NoteAs(sessionID, "system",
		fmt.Sprintf("后台任务停在了需要你批准的操作上：%s。批准后它会接着做；拒绝则这次任务到此为止。", p.ToolName),
		map[string]any{"source": t.Kind, "task_id": t.ID, "approval_id": approvalID})
	b, _ := json.Marshal(map[string]any{"result": "", "pending_approval": approvalID, "tool_name": p.ToolName})
	emit(taskhub.Event{Type: taskhub.EventDone, Payload: string(b)})
	return nil
}
