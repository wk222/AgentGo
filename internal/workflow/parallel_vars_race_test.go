package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Parallel branches used to share one Vars map: two branches publishing the same
// "<nodeID>.<output>" key wrote it concurrently (a data race, and one value was
// silently clobbered). Each branch now writes its own VarBag and what it wrote is
// merged in branch declaration order through the reducer configured for that
// variable. Run with -race: these tests must stay clean.

func parallelWriterManifest(t *testing.T) NodeManifest {
	t.Helper()
	spec := NodeSpec{
		ID:          "writer",
		Description: "echoes its tag input as output v",
		Inputs:      []NodeField{{Name: "tag"}},
		Outputs:     []NodeField{{Name: "v"}},
		Backend:     NodeBackend{Kind: BackendTool, Ref: "emit"},
	}
	if err := spec.Normalize(); err != nil {
		t.Fatal(err)
	}
	return NodeManifest{NodeSpec: spec, Version: 1}
}

// writerBranch is a sub-flowgram whose custom node uses node id "w" on purpose,
// so both branches publish the same key "w.v".
func writerBranch(t *testing.T, tag string) string {
	t.Helper()
	doc := FlowgramDocument{
		Nodes: []FlowgramNode{
			{ID: "s", Type: "Start"},
			{ID: "w", Type: "custom", Data: map[string]any{
				"node_id": "writer",
				"inputs":  map[string]any{"tag": tag},
			}},
			{ID: "e", Type: "End"},
		},
		Edges: []FlowgramEdge{
			{SourceNodeID: "s", TargetNodeID: "w"},
			{SourceNodeID: "w", TargetNodeID: "e"},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func parallelWriterNode(t *testing.T, reducers map[string]any) Node {
	t.Helper()
	cfg := map[string]any{
		"merge_strategy": "json_array",
		"parallel_branches": []any{
			map[string]any{"target": "a", "flowgram": writerBranch(t, "A")},
			map[string]any{"target": "b", "flowgram": writerBranch(t, "B")},
		},
	}
	if reducers != nil {
		cfg["var_reducers"] = reducers
	}
	return Node{ID: "par", Type: "parallel", Config: cfg}
}

func parallelWriterContext(t *testing.T) RunContext {
	t.Helper()
	manifest := parallelWriterManifest(t)
	return RunContext{
		Vars:        NewVarBag(),
		ResolveNode: func(id string) (NodeManifest, bool) { return manifest, id == "writer" },
		ToolRunner: ToolRunnerFunc(func(_ context.Context, _, args string) (string, error) {
			var in struct{ Tag string }
			_ = json.Unmarshal([]byte(args), &in)
			out, _ := json.Marshal(map[string]string{"v": in.Tag})
			return string(out), nil
		}),
	}
}

// TestParallelBranchesDoNotWriteOneVarsBag is the race guard: both branches write
// "w.v" in every iteration, and nothing may race. With the default reducer the
// last branch in declaration order wins, deterministically.
func TestParallelBranchesDoNotWriteOneVarsBag(t *testing.T) {
	node := parallelWriterNode(t, nil)
	ex := &ParallelNodeExecutor{}
	for i := 0; i < 30; i++ {
		rc := parallelWriterContext(t)
		if _, err := ex.Execute(context.Background(), node, "", "", rc); err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		got, ok := rc.Vars.Get("w.v")
		if !ok || got != "B" {
			t.Fatalf("iteration %d: default reducer keeps the last branch, got %q (set=%v)", i, got, ok)
		}
	}
}

// TestParallelBranchVarsAppendInBranchOrder is what the merge exists for: neither
// branch's value is lost, and the order is the branch order, not the finish order.
func TestParallelBranchVarsAppendInBranchOrder(t *testing.T) {
	node := parallelWriterNode(t, map[string]any{"w.v": "append"})
	ex := &ParallelNodeExecutor{}
	for i := 0; i < 30; i++ {
		rc := parallelWriterContext(t)
		if _, err := ex.Execute(context.Background(), node, "", "", rc); err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		got, _ := rc.Vars.Get("w.v")
		if got != `["A","B"]` {
			t.Fatalf("iteration %d: append must collect both branches in branch order, got %s", i, got)
		}
	}
}

func TestParallelBranchVarsReducers(t *testing.T) {
	ex := &ParallelNodeExecutor{}

	rc := parallelWriterContext(t)
	if _, err := ex.Execute(context.Background(), parallelWriterNode(t, map[string]any{"w.v": "first"}), "", "", rc); err != nil {
		t.Fatal(err)
	}
	if got, _ := rc.Vars.Get("w.v"); got != "A" {
		t.Fatalf("first keeps the first branch, got %q", got)
	}

	rc = parallelWriterContext(t)
	_, err := ex.Execute(context.Background(), parallelWriterNode(t, map[string]any{"w.v": "error"}), "", "", rc)
	if err == nil || !strings.Contains(err.Error(), `variable "w.v" was written by parallel branches with different values`) {
		t.Fatalf("error reducer must refuse a collision, got %v", err)
	}

	rc = parallelWriterContext(t)
	_, err = ex.Execute(context.Background(), parallelWriterNode(t, map[string]any{"w.v": "newest"}), "", "", rc)
	if err == nil || !strings.Contains(err.Error(), `is unknown (want last, first, append or error)`) {
		t.Fatalf("an unknown reducer must fail the node, got %v", err)
	}
}
