package agent

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The deterministic path end to end: template stored once, fired later —
// instantiation renders dates at fire time and the graph runs with no
// re-planning step anywhere in between.
func TestRunTemplateGraphInstantiatesAtFireTimeAndRuns(t *testing.T) {
	rig := newGraphRig(t, answerByTask)
	ctx := context.Background()

	tpl := TaskTemplate{
		Name: "晨间巡检",
		Goal: "{{date}}的晨间巡检",
		Tasks: []TaskSpec{
			{ID: "TASK_A", Agent: "分析师", Title: "取数", Task: "取{{date}}的数据"},
			{ID: "TASK_B", Agent: "工程师", Title: "写稿", Task: "根据取数写稿", DependsOn: []string{"TASK_A"}},
		},
	}
	if _, err := rig.store.SaveTemplate(ctx, tpl, 20); err != nil {
		t.Fatal(err)
	}

	rep, dup, err := rig.runner.RunTemplateGraph(ctx, rig.cfg, "sess-fire", "晨间巡检", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if dup {
		t.Fatal("first fire must not dedupe")
	}
	today := time.Now().Format("2006-01-02")
	if !strings.Contains(rep.Run.Goal, today) {
		t.Fatalf("the goal must render the fire-time date, got %q", rep.Run.Goal)
	}
	st := rig.statuses(t, rep.Run.ID)
	if st["TASK_A"] != "done" || st["TASK_B"] != "done" {
		t.Fatalf("the graph must run to completion: %v", st)
	}
}

func TestRunTemplateGraphNamesWhatIsMissing(t *testing.T) {
	rig := newGraphRig(t, answerByTask)
	ctx := context.Background()
	if _, _, err := rig.runner.RunTemplateGraph(ctx, rig.cfg, "s", "不存在的模板", nil, ""); err == nil || !strings.Contains(err.Error(), "不存在的模板") {
		t.Fatalf("a missing template must say its name, got %v", err)
	}

	// A template whose required variable is not supplied must fail before
	// anything starts — the member must never receive a task with a hole.
	tpl := TaskTemplate{
		Name:  "需要变量",
		Goal:  "g",
		Tasks: []TaskSpec{{ID: "TASK_A", Agent: "分析师", Title: "t", Task: "口径是{{口径}}"}},
	}
	if _, err := rig.store.SaveTemplate(ctx, tpl, 20); err != nil {
		t.Fatal(err)
	}
	_, _, err := rig.runner.RunTemplateGraph(ctx, rig.cfg, "s", "需要变量", map[string]string{}, "")
	if err == nil || !strings.Contains(err.Error(), "口径") {
		t.Fatalf("a missing variable must be named, got %v", err)
	}
	if runs, _ := rig.store.ListRuns(ctx, "", 10); len(runs) != 0 {
		t.Fatal("nothing may start when instantiation fails")
	}
}
