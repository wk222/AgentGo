package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/governance"
)

func TestDeliverablePathsMustBeRelativeAndInsideTheWorkspace(t *testing.T) {
	for _, bad := range []string{"/etc/passwd", `C:\x\a.md`, "../a.md", "a/../../b.md", "."} {
		if _, err := cleanDeliverables("a", []string{bad}); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	got, err := cleanDeliverables("a", []string{" out/a.md ", `out\a.md`, "", "./b.md"})
	if err != nil || strings.Join(got, ",") != "out/a.md,b.md" {
		t.Errorf("paths are cleaned and deduplicated: %v %v", got, err)
	}
	many := make([]string, maxDeliverablesPerTask+1)
	for i := range many {
		many[i] = "f" + string(rune('a'+i)) + ".md"
	}
	if err := validateTaskGraph([]TaskSpec{{ID: "a", Agent: "x", Task: "t", Deliverables: many}}, 5); err == nil {
		t.Error("too many files for one task must be refused when the graph is checked")
	}
}

func TestGraphHashSeesDeliverables(t *testing.T) {
	a := []TaskSpec{spec("a", "x")}
	b := []TaskSpec{{ID: "a", Agent: "x", Task: "TASK_A", Deliverables: []string{"out/a.md"}}}
	if graphHash("s", a) == graphHash("s", b) {
		t.Error("asking for a file is a different graph")
	}
}

// a reports done but leaves nothing: a fails with the missing path named, b (needs a) is skipped, c (its file is
// there) is done. The member is told which files it will be checked on.
func TestTaskThatReportsDoneWithoutItsFilesFailsAndSkipsWhatNeedsIt(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "out", "c.md"), []byte("内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "out", "empty.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	specs := []TaskSpec{
		{ID: "a", Agent: "工程师", Task: "TASK_A", Deliverables: []string{"out/a.md", "out/empty.md"}},
		spec("b", "分析师", "a"),
		{ID: "c", Agent: "测试员", Task: "TASK_C", Deliverables: []string{"out/c.md"}},
	}
	ctx := governance.WithWorkspaceRoot(context.Background(), root)
	rep, _, err := g.runner.StartTaskGraph(ctx, g.cfg, "mgr-del1", "", specs, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := g.statuses(t, rep.Run.ID)
	want := map[string]string{"a": HandoffFailed, "b": TaskSkipped, "c": HandoffDone}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("task %s: want %s, graph is %v", id, st, got)
		}
	}
	if rep.Run.Status != HandoffFailed {
		t.Errorf("a failed task fails the graph: %+v", rep.Run)
	}
	for _, task := range rep.Tasks {
		if task.LocalID == "a" {
			if !strings.Contains(task.Result, "out/a.md") || !strings.Contains(task.Result, "out/empty.md") || !strings.Contains(task.Result, "结果A") {
				t.Errorf("the reason names the missing files and keeps what the member said: %q", task.Result)
			}
			h, ok, _ := g.store.GetHandoff(ctx, task.HandoffID)
			if !ok || h.Status != HandoffFailed {
				t.Errorf("the board record must say failed too: %+v", h)
			}
		}
		if task.LocalID == "b" && !strings.Contains(task.Result, "依赖的「a」") {
			t.Errorf("b says why it did not start: %q", task.Result)
		}
	}
	told := false
	for _, body := range g.up.Bodies() {
		if strings.Contains(body, "TASK_A") && strings.Contains(body, "[必须交付的文件]") && strings.Contains(body, "out/a.md") {
			told = true
		}
	}
	if !told {
		t.Error("the member must be told which files it is checked on")
	}
	if !strings.Contains(GraphReportText(rep), "没有全部完成") {
		t.Errorf("the manager must be told it was not completed:\n%s", GraphReportText(rep))
	}
}

func TestTaskWhoseFilesAreThereIsDoneAndAGraphWithoutAWorkspaceIsNotJudged(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	specs := []TaskSpec{{ID: "a", Agent: "工程师", Task: "TASK_A", Deliverables: []string{"a.md"}}, spec("b", "分析师", "a")}
	rep, _, err := g.runner.StartTaskGraph(governance.WithWorkspaceRoot(context.Background(), root), g.cfg, "mgr-del2", "", specs, 0)
	if err != nil || rep.Run.Status != HandoffDone {
		t.Fatalf("files in place, graph done: %+v err=%v", rep.Run, err)
	}
	g.runner.workspaceRoot = ""
	specs = []TaskSpec{{ID: "a", Agent: "工程师", Task: "TASK_A", Deliverables: []string{"nowhere.md"}}}
	rep, _, err = g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-del3", "", specs, 0)
	if err != nil || rep.Run.Status != HandoffDone {
		t.Fatalf("without a workspace to look in nothing is judged: %+v err=%v", rep.Run, err)
	}
}
