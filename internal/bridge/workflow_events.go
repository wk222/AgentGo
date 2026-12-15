package bridge

import (
	"agentgo/internal/workflow"
)

// recordWorkflowEvent persists step records and emits UI events (notify → workflow:notify).
func (r *Runtime) recordWorkflowEvent(e workflow.Event) {
	if r.wfStore != nil {
		switch e.Type {
		case "node_start":
			_ = r.wfStore.SaveStep(workflow.StepRecord{
				ID: e.ID, RunID: e.RunID, NodeID: e.NodeID, NodeType: e.NodeType,
				Status: "running", Input: e.Input, CreatedAt: e.Timestamp, UpdatedAt: e.Timestamp,
			})
		case "node_done":
			_ = r.wfStore.SaveStep(workflow.StepRecord{
				ID: e.ID, RunID: e.RunID, NodeID: e.NodeID, NodeType: e.NodeType,
				Status: "completed", Input: e.Input, Output: e.Output, UpdatedAt: e.Timestamp,
			})
		case "node_error":
			_ = r.wfStore.SaveStep(workflow.StepRecord{
				ID: e.ID, RunID: e.RunID, NodeID: e.NodeID, NodeType: e.NodeType,
				Status: "failed", Input: e.Input, Error: e.Error, UpdatedAt: e.Timestamp,
			})
			if r.ProactiveSettings().Enabled {
				r.world().ApplyExternalSignal("workflow_error", "workflow", e.NodeID, e.Error, true, storeNow())
			}
			r.RouteAttention(AttentionEvent{
				Source:   "workflow",
				Category: "task_result",
				Title:    "工作流节点失败 (" + e.NodeID + ")",
				Body:     e.Error,
				TaskID:   e.RunID,
				Priority: "high",
			})
		}
	}
	// A node reporting progress while it runs: nothing to persist, just forward it.
	if e.Type == workflow.NodeEventType && eventsOn() {
		emitEvent("workflow:node-event", map[string]any{
			"run_id":  e.RunID,
			"node_id": e.NodeID,
			"kind":    e.Input,
			"text":    e.Output,
		})
	}
	if e.Type == "notify" || e.NodeType == "notify" {
		if eventsOn() {
			emitEvent("workflow:notify", map[string]any{
				"run_id":  e.RunID,
				"node_id": e.NodeID,
				"channel": e.Output,
				"message": e.Input,
			})
		}
		r.RouteAttention(AttentionEvent{
			Source:   "workflow",
			Category: "task_result",
			Title:    "工作流通知 (" + e.NodeID + ")",
			Body:     e.Input,
			TaskID:   e.RunID,
			Priority: "normal",
		})
	}
}
