package bridge

import (
	"context"
	"fmt"
	"os"
	"strings"

	"agentgo/internal/agent"
)

// A task graph the manager submitted (run_task_graph) is shown on the team's task overview next to the plain
// hand-offs; its tasks are board records too, so each one can be stopped like any other.

// taskGraphDTO is a graph with its tasks, as the screen reads it.
type taskGraphDTO = agent.GraphReport

// ListTaskGraphs returns the active project's graphs with their tasks, newest first.
func (s *AppService) ListTaskGraphs(limit int) map[string]any {
	store := s.rt.teamStore()
	if store == nil {
		return map[string]any{"success": false, "error": errTeamStoreUnavailable.Error()}
	}
	runs, err := store.ListRuns(context.Background(), s.teamProject(), limit)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	graphs := make([]taskGraphDTO, 0, len(runs))
	for _, run := range runs {
		tasks, err := store.Tasks(context.Background(), run.ID)
		if err != nil {
			return map[string]any{"success": false, "error": err.Error()}
		}
		graphs = append(graphs, taskGraphDTO{Run: run, Tasks: tasks})
	}
	return map[string]any{"success": true, "graphs": graphs}
}

// CancelTaskGraph stops a whole graph: tasks that have not started never will, and the ones being worked on or
// waiting for the person are stopped the way a single task is.
func (s *AppService) CancelTaskGraph(runID string) map[string]any {
	runID = strings.TrimSpace(runID)
	runner := s.rt.AgentRunner()
	if runner == nil || runner.TeamStore() == nil || runID == "" {
		return map[string]any{"success": false, "error": "团队看板不可用"}
	}
	run, ok, err := runner.TeamStore().GetRun(context.Background(), runID)
	switch {
	case err != nil:
		return map[string]any{"success": false, "error": err.Error()}
	case !ok:
		return map[string]any{"success": false, "error": "没有这张任务图"}
	case run.Status != agent.GraphRunning && run.Status != agent.GraphWaiting:
		return map[string]any{"success": false, "error": "这张任务图已经结束了"}
	}
	tasks, err := runner.CancelTaskGraph(context.Background(), runID)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	stopped := 0
	for _, t := range tasks {
		if t.HandoffID == "" || (t.Status != agent.HandoffRunning && t.Status != agent.HandoffWaiting) {
			continue
		}
		if r := s.CancelHandoff(t.HandoffID); r["success"] == true {
			stopped++
		}
	}
	if !runner.ContinueGraph(runID) {
		runner.SettleIdleGraph(context.Background(), runID)
	}
	return map[string]any{"success": true, "stopped": stopped}
}

// onGraphDone tells the manager's conversation that a graph which went on after its call had returned (a member
// the person approved, and what depended on it) has finished.
func (rt *Runtime) onGraphDone(ctx context.Context, rep agent.GraphReport) {
	text := fmt.Sprintf("你之前提交的任务图 %s 在后台结束了，下面是结果（不需要重新提交）：\n%s", rep.Run.ID, agent.GraphReportText(rep))
	rt.appService().tellManager(ctx, rep.Run.SessionID, text, map[string]any{"source": "task_graph", "run_id": rep.Run.ID}, nil)
	if graphWakeEnabled() && rep.Run.Status != agent.HandoffCanceled {
		// The note above only lands in the transcript. Nobody asked the manager anything, so without a turn the
		// person's job ends with a report no one has written; the manager gets a turn of its own to write it.
		rt.AgentRunner().QueueSessionMessage(rep.Run.SessionID, fmt.Sprintf(
			"[任务图结束] 你提交的任务图 %s 在后台结束了（状态：%s，各任务结果见上面的系统记录）。请据此向用户交付他最初要的东西；没做完或失败的如实说明原因，不要把没做的说成做完了。", rep.Run.ID, rep.Run.Status))
	}
}

// graphWakeEnabled is false when AGENTGO_TASKGRAPH_WAKE=0: a graph that ends in the background then only leaves
// its note, and the manager speaks when the person next writes.
func graphWakeEnabled() bool { return strings.TrimSpace(os.Getenv("AGENTGO_TASKGRAPH_WAKE")) != "0" }
