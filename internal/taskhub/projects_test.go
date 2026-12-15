package taskhub

import (
	"context"
	"testing"
)

func TestTaskTakesTheProjectOfItsSession(t *testing.T) {
	h := newTestHub(t, func(ctx context.Context, tk Task, emit func(Event)) error { return nil })
	h.SetProjectResolver(func(sessionID string) (string, string) {
		if sessionID == "s1" {
			return "proj_1", `D:\code\one`
		}
		return "", ""
	})
	h.SetDefaultProject("proj_default", `D:\code\default`)

	own, err := h.Start("manual", "s1", "整理日志")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if own.ProjectID != "proj_1" || own.ProjectRoot != `D:\code\one` {
		t.Fatalf("task project = %q / %q", own.ProjectID, own.ProjectRoot)
	}
	// A session the resolver knows nothing about falls back to the default.
	fallback, err := h.Start("manual", "s2", "别的")
	if err != nil {
		t.Fatalf("start fallback: %v", err)
	}
	if fallback.ProjectID != "proj_default" || fallback.ProjectRoot != `D:\code\default` {
		t.Fatalf("fallback project = %q / %q", fallback.ProjectID, fallback.ProjectRoot)
	}

	// Both survive a reload from the database, not just the in-memory task.
	for _, want := range []Task{own, fallback} {
		got, err := h.Get(want.ID)
		if err != nil {
			t.Fatalf("get %s: %v", want.ID, err)
		}
		if got.ProjectID != want.ProjectID || got.ProjectRoot != want.ProjectRoot {
			t.Fatalf("reloaded %s = %q / %q, want %q / %q", want.ID, got.ProjectID, got.ProjectRoot, want.ProjectID, want.ProjectRoot)
		}
	}
	list, err := h.List(10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list has %d tasks", len(list))
	}
	byID := map[string]Task{}
	for _, tk := range list {
		byID[tk.ID] = tk
	}
	if byID[own.ID].ProjectID != "proj_1" || byID[fallback.ID].ProjectID != "proj_default" {
		t.Fatalf("list projects = %+v", list)
	}
}

func TestTaskWithoutAnyProjectStaysUnbound(t *testing.T) {
	h := newTestHub(t, func(ctx context.Context, tk Task, emit func(Event)) error { return nil })

	tk, err := h.Start("manual", "s1", "没有项目")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if tk.ProjectID != "" || tk.ProjectRoot != "" {
		t.Fatalf("task got a project: %+v", tk)
	}
	got, err := h.Get(tk.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectID != "" || got.ProjectRoot != "" {
		t.Fatalf("reloaded task got a project: %+v", got)
	}

	// StartInProject names the project itself, whatever the resolver says.
	named, err := h.StartInProject("manual", "s1", "点名", "proj_x", `D:\code\x`)
	if err != nil {
		t.Fatalf("start in project: %v", err)
	}
	if named.ProjectID != "proj_x" || named.ProjectRoot != `D:\code\x` {
		t.Fatalf("named task = %+v", named)
	}
	if got, _ = h.Get(named.ID); got.ProjectID != "proj_x" {
		t.Fatalf("reloaded named task = %+v", got)
	}
}
