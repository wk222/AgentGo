package studio

import (
	"context"
	"fmt"

	"agentgo/internal/workflow"
)

// NodeHalt stops a run with the QC report as the reason: a failed check is not a completed run.
const NodeHalt = "studio_halt"

// SliceWorkflowID is the id of the one-shot vertical slice workflow.
const SliceWorkflowID = "studio-shot-slice"

// SliceWorkflow is one shot: ticket -> preflight -> video -> frames -> QC -> gate -> review -> human -> ingest.
//
// The gate sends a failed QC to halt (the run errors out and nothing reaches the human); everything else, including
// "unknown", goes to review. Edge order matters: with no matching rule the engine takes the first edge, so the
// normal path is listed first and the failure rule second.
func SliceWorkflow() workflow.Definition {
	return workflow.Definition{
		ID:          SliceWorkflowID,
		Name:        "studio shot slice",
		Description: "一个镜头：预检 → 出视频 → 抽帧 → 质检 → 人工审批 → 入库",
		Nodes: []workflow.Node{
			{ID: "start", Type: "start"},
			{ID: "preflight", Type: NodePreflight},
			{ID: "video", Type: NodeVideo},
			{ID: "frames", Type: NodeFrames},
			{ID: "qc", Type: NodeQC},
			{ID: "gate", Type: "condition"},
			{ID: "review", Type: NodeReview},
			{ID: "ask", Type: "ask_user"},
			{ID: "ingest", Type: NodeIngest},
			{ID: "end", Type: "end"},
			{ID: "halt", Type: NodeHalt},
		},
		Edges: []workflow.Edge{
			{From: "start", To: "preflight"},
			{From: "preflight", To: "video"},
			{From: "video", To: "frames"},
			{From: "frames", To: "qc"},
			{From: "qc", To: "gate"},
			{From: "gate", To: "review"},
			{From: "gate", To: "halt", When: `contains:"verdict":"fail"`},
			{From: "review", To: "ask"},
			{From: "ask", To: "ingest"},
			{From: "ingest", To: "end"},
		},
	}
}

func (d Deps) halt(_ context.Context, _, last string) (string, error) {
	return "", fmt.Errorf("质检未通过，已停止，不进入审批: %s", truncate(last, 400))
}
