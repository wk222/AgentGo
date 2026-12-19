package bridge

import (
	"context"
	"fmt"
	"strings"

	"agentgo/internal/agent"
	"agentgo/internal/core"
)

const canceledOnBoardResult = "用户取消了这项任务"

// CancelHandoff stops one task on the team board. What that takes depends on where the member is:
//   - working: its run is ended (the manager reads a plain "the person stopped it" report and goes on);
//   - waiting for the person: the pause is refused, as if the wait had run out;
//   - recorded as running but with nothing working on it (the process that ran it is gone): the record is closed.
//
// A task that is already over is refused rather than rewritten.
func (s *AppService) CancelHandoff(id string) map[string]any {
	id = strings.TrimSpace(id)
	runner := s.rt.AgentRunner()
	if runner == nil || runner.TeamStore() == nil || id == "" {
		return map[string]any{"success": false, "error": "团队看板不可用"}
	}
	if agent.CancelMemberRun(id) {
		return map[string]any{"success": true, "state": "running"}
	}
	ctx := context.Background()
	h, ok, err := runner.TeamStore().GetHandoff(ctx, id)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	if !ok {
		return map[string]any{"success": false, "error": "没有这项任务"}
	}
	if h.Status != agent.HandoffWaiting && h.Status != agent.HandoffRunning {
		return map[string]any{"success": false, "error": "这项任务已经结束了"}
	}
	if h.Status == agent.HandoffWaiting {
		for _, pr := range s.rt.pending.Snapshot() {
			if pr.ResumeKind == agent.ResumeKindSubagent && pr.HandoffID == id {
				if s.endSubagentPause(pr.ApprovalID, "任务被用户取消", canceledPauseText, agent.HandoffCanceled, canceledOnBoardResult) {
					return map[string]any{"success": true, "state": "waiting"}
				}
				return map[string]any{"success": false, "error": "这项任务刚刚已经有了结果"}
			}
		}
	}
	// Nothing holds the task: the board record is all that is left of it.
	if err := runner.TeamStore().FinishHandoff(ctx, id, agent.HandoffCanceled, canceledOnBoardResult); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "state": "stale"}
}

func canceledPauseText(pr core.PendingRun) string {
	return fmt.Sprintf("你取消了「%s」的任务，它停在「%s」等你决定的地方，没有执行，任务没有做完。不要重新派发同一任务，除非用户要求。", pr.Member, pr.ToolName)
}

// canceledLegText is the manager's record of a resumed member the person stopped while it was working.
func canceledLegText(member string) string {
	return fmt.Sprintf("你取消了「%s」的任务，他已经停下，任务没有做完。不要重新派发同一任务，除非用户要求。", member)
}
