package agentpack

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/nodeforge"
	"agentgo/internal/workflow"
)

// nodeEngine is an Engine with the evolution tools registered plus a fake backend.
func nodeEngine(t *testing.T) *Engine {
	t.Helper()
	e := newVersionEngine(t)
	if err := RegisterEvolutionTools(e.Reg, e); err != nil {
		t.Fatal(err)
	}
	shout, err := utils.InferTool("shout", "uppercases text", func(_ context.Context, in textArgs) (map[string]any, error) {
		return map[string]any{"shouted": strings.ToUpper(in.Text), "length": len(in.Text)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Reg.AddTool(shout)
	return e
}

type textArgs struct {
	Text string `json:"text"`
}

func call(t *testing.T, e *Engine, tool string, args any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(args)
	raw, err := e.Reg.InvokeJSON(context.Background(), tool, string(b))
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s returned %q: %v", tool, raw, err)
	}
	return out
}

func ok(t *testing.T, out map[string]any) {
	t.Helper()
	if out["success"] != true {
		t.Fatalf("expected success, got %v", out)
	}
}

func failed(t *testing.T, out map[string]any, contains string) {
	t.Helper()
	msg, _ := out["error"].(string)
	if out["success"] != false || !strings.Contains(msg, contains) {
		t.Fatalf("expected failure containing %q, got %v", contains, out)
	}
}

func shoutSpec() workflow.NodeSpec {
	return workflow.NodeSpec{
		ID: "shout_text", Description: "uppercases a text and reports its length",
		Inputs:  []workflow.NodeField{{Name: "text"}},
		Outputs: []workflow.NodeField{{Name: "shouted"}, {Name: "length", Type: "integer"}},
		Backend: workflow.NodeBackend{Kind: "tool", Ref: "shout"},
		Tests: []workflow.NodeTest{
			{Name: "basic", Inputs: map[string]any{"text": "hello"}, Expect: workflow.NodeExpect{Outputs: map[string]any{"shouted": "HELLO", "length": 5}}},
		},
	}
}

func TestDefineNodePublishesAndAWorkflowRunsIt(t *testing.T) {
	e := nodeEngine(t)
	out := call(t, e, "define_workflow_node", map[string]any{"action": "create", "spec": shoutSpec()})
	ok(t, out)
	if node := out["node"].(map[string]any); node["version"] != 1.0 || node["use_as"] != "type custom:shout_text" {
		t.Fatalf("node = %v", node)
	}
	if tests := out["tests"].([]any); len(tests) != 1 || tests[0].(map[string]any)["passed"] != true {
		t.Fatalf("tests = %v", out["tests"])
	}

	def := workflow.Definition{
		ID: "uses_shout", Name: "uses shout",
		Nodes: []workflow.Node{
			{ID: "s", Type: "start"},
			{ID: "n", Type: "custom:shout_text", Config: map[string]any{"inputs": map[string]any{"text": "{{input}}"}}},
			{ID: "e", Type: "end"},
		},
		Edges: []workflow.Edge{{From: "s", To: "n"}, {From: "n", To: "e"}},
	}
	saved := call(t, e, "save_workflow_definition", map[string]any{"definition": def})
	ok(t, saved)
	// Saving runs nothing; the result names the tool that runs it.
	if how, _ := saved["run_with"].(string); !strings.HasPrefix(how, "workflow_uses_shout ") {
		t.Fatalf("run_with = %q", saved["run_with"])
	}

	rc := nodeforge.New(e.nodeDeps()).RunContext("")
	rc.Input = "agent made this"
	got, err := workflow.Execute(context.Background(), def, rc)
	if err != nil || got != `{"length":15,"shouted":"AGENT MADE THIS"}` {
		t.Fatalf("got %q err %v", got, err)
	}

	listed := call(t, e, "list_workflow_nodes", map[string]any{})
	if listed["count"] != 1.0 || !strings.Contains(listed["nodes"].([]any)[0].(map[string]any)["description"].(string), "uppercases") {
		t.Fatalf("list = %v", listed)
	}
	detail := call(t, e, "list_workflow_nodes", map[string]any{"id": "shout_text"})
	if users := detail["used_by"].([]any); len(users) != 1 || users[0] != "uses_shout" {
		t.Fatalf("detail = %v", detail)
	}
	catalog, _ := e.Catalog(context.Background())
	if nodes, _ := catalog["workflow_nodes"].([]map[string]string); len(nodes) != 1 || nodes[0]["id"] != "shout_text" {
		t.Fatalf("catalog = %v", catalog["workflow_nodes"])
	}
}

func TestSaveWorkflowDefinitionLintsReferences(t *testing.T) {
	e := nodeEngine(t)
	mk := func(nodes ...workflow.Node) workflow.Definition {
		all := append([]workflow.Node{{ID: "s", Type: "start"}}, nodes...)
		all = append(all, workflow.Node{ID: "e", Type: "end"})
		var edges []workflow.Edge
		for i := 0; i+1 < len(all); i++ {
			edges = append(edges, workflow.Edge{From: all[i].ID, To: all[i+1].ID})
		}
		return workflow.Definition{ID: "lint_wf", Name: "lint wf", Nodes: all, Edges: edges}
	}
	save := func(d workflow.Definition) map[string]any {
		return call(t, e, "save_workflow_definition", map[string]any{"definition": d})
	}
	for _, c := range []struct {
		name string
		def  workflow.Definition
		want string
	}{
		{"unknown tool", mk(workflow.Node{ID: "a", Type: "tool", ToolName: "ghost_tool"}), `tool "ghost_tool" is not registered`},
		{"unknown node type", mk(workflow.Node{ID: "a", Type: "teleport"}), `unknown node type "teleport"`},
		{"undefined custom node", mk(workflow.Node{ID: "a", Type: "custom:ghost_node"}), `custom node "ghost_node" is not defined`},
		{"missing subworkflow", mk(workflow.Node{ID: "a", Type: "subworkflow", ToolName: "ghost_wf"}), `workflow "ghost_wf" does not exist`},
		{"self reference", mk(workflow.Node{ID: "a", Type: "subworkflow", ToolName: "lint_wf"}), "workflow cycle: lint_wf -> lint_wf"},
	} {
		out := save(c.def)
		failed(t, out, c.want)
		if !strings.Contains(out["error"].(string), "nothing was saved") {
			t.Errorf("%s: %v", c.name, out["error"])
		}
	}
	if _, err := e.WF.Get("lint_wf"); err == nil {
		t.Fatal("a workflow with errors must not be stored")
	}

	good := save(mk(workflow.Node{ID: "a", Type: "tool", ToolName: "shout", ArgsJSON: `{"text":"{{input}}"}`}))
	ok(t, good)
	if w, _ := good["warnings"].([]any); len(w) != 1 || !strings.Contains(w[0].(map[string]any)["message"].(string), "do not expand") {
		t.Fatalf("a saved workflow still reports warnings: %v", good)
	}
	if _, err := e.WF.Get("lint_wf"); err != nil {
		t.Fatal(err)
	}
}
