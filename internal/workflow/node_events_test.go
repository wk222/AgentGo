package workflow

import (
	"context"
	"encoding/json"
	"testing"
)

// emittingNode reports progress from inside the node, the way a long-running
// plugin node would.
type emittingNode struct{}

func (emittingNode) Execute(_ context.Context, n Node, _, _ string, rc RunContext) (string, error) {
	rc.EmitNodeEvent(n.ID, "progress", "half way")
	return "done", nil
}

func nodeEvents(log *eventLog) []Event {
	log.mu.Lock()
	defer log.mu.Unlock()
	var out []Event
	for _, e := range log.events {
		if e.Type == NodeEventType {
			out = append(out, e)
		}
	}
	return out
}

func TestNodeCanEmitProgressWhileItRuns(t *testing.T) {
	dispose, err := RegisterNodeExecutor("emitting_probe", emittingNode{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dispose)

	log := &eventLog{}
	rc := RunContext{Vars: NewVarBag(), RunID: "r1", OnEvent: log.add}
	def := Definition{
		ID: "emit-wf", Name: "emit-wf",
		Nodes: []Node{
			{ID: "s", Type: "start"},
			{ID: "n", Type: "emitting_probe"},
			{ID: "e", Type: "end"},
		},
		Edges: []Edge{{From: "s", To: "n"}, {From: "n", To: "e"}},
	}
	if out, err := Execute(context.Background(), def, rc); err != nil || out != "done" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	got := nodeEvents(log)
	if len(got) != 1 {
		t.Fatalf("node events = %d, want 1 (%v)", len(got), got)
	}
	if got[0].NodeID != "n" || got[0].RunID != "r1" || got[0].Input != "progress" || got[0].Output != "half way" {
		t.Fatalf("event = %+v", got[0])
	}
	if got[0].NodeType != "" {
		t.Fatalf("a node event must not carry a node type (the host keys notifications on it), got %q", got[0].NodeType)
	}
}

func TestParallelReportsEachBranchInOrder(t *testing.T) {
	branch := func(tag string) string {
		doc := FlowgramDocument{
			Nodes: []FlowgramNode{
				{ID: "s", Type: "Start"},
				{ID: "c", Type: "Code", Data: map[string]any{"code": tag}},
				{ID: "e", Type: "End"},
			},
			Edges: []FlowgramEdge{
				{SourceNodeID: "s", TargetNodeID: "c"},
				{SourceNodeID: "c", TargetNodeID: "e"},
			},
		}
		raw, _ := json.Marshal(doc)
		return string(raw)
	}
	node := Node{
		ID: "par", Type: "parallel",
		Config: map[string]any{
			"merge_strategy": "json_array",
			"parallel_branches": []any{
				map[string]any{"target": "a", "flowgram": branch("A")},
				map[string]any{"target": "b", "flowgram": branch("B")},
			},
		},
	}
	log := &eventLog{}
	rc := RunContext{Vars: NewVarBag(), OnEvent: log.add}
	if _, err := (&ParallelNodeExecutor{}).Execute(context.Background(), node, "", "", rc); err != nil {
		t.Fatal(err)
	}
	got := nodeEvents(log)
	if len(got) != 2 || got[0].Output != "branch 1 of 2 finished" || got[1].Output != "branch 2 of 2 finished" {
		t.Fatalf("branch events must follow branch order, got %+v", got)
	}
}

func TestLoopReportsEachItem(t *testing.T) {
	sub := FlowgramDocument{
		Nodes: []FlowgramNode{
			{ID: "s", Type: "Start"},
			{ID: "c", Type: "Code", Data: map[string]any{"code": "{{var.item}}"}},
			{ID: "e", Type: "End"},
		},
		Edges: []FlowgramEdge{
			{SourceNodeID: "s", TargetNodeID: "c"},
			{SourceNodeID: "c", TargetNodeID: "e"},
		},
	}
	raw, _ := json.Marshal(sub)
	node := Node{
		ID: "loop1", Type: "loop",
		Config: map[string]any{
			"collection":   `["a","b","c"]`,
			"item_var":     "item",
			"sub_flowgram": string(raw),
		},
	}
	log := &eventLog{}
	rc := RunContext{Vars: NewVarBag(), OnEvent: log.add}
	if _, err := (&LoopNodeExecutor{}).Execute(context.Background(), node, "", `[]`, rc); err != nil {
		t.Fatal(err)
	}
	got := nodeEvents(log)
	if len(got) != 3 || got[0].Output != "item 1 of 3 finished" || got[2].Output != "item 3 of 3 finished" {
		t.Fatalf("item events = %+v", got)
	}
}

func TestEmitNodeEventWithoutAListenerIsHarmless(t *testing.T) {
	RunContext{}.EmitNodeEvent("n", "progress", "text")
	RunContext{OnEvent: func(Event) {}}.EmitNodeEvent("", "progress", "text")
}
