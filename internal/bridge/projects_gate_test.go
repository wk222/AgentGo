package bridge

import (
	"errors"
	"strings"
	"testing"

	"agentgo/internal/taskhub"
)

func TestATurnIsRefusedWhenTheSessionBelongsToAnotherProject(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	res := svc.NewSession("对话")
	if res["success"] != true {
		t.Fatalf("NewSession = %+v", res)
	}
	id, _ := res["id"].(string)
	_, home := rt.ActiveProject()

	// The workspace moves away; the conversation stays in its project.
	if _, err := rt.SetWorkspaceRoot(t.TempDir()); err != nil {
		t.Fatalf("switch workspace: %v", err)
	}
	// Non-interactive transports keep the old one-workspace refusal. The desktop
	// send path opts into the session's own project, so it is covered separately.
	out := svc.RunEngineSync(EinoEngineID, id, "你好", nil, nil)
	if !strings.Contains(out.Error, "project_mismatch") {
		t.Fatalf("the turn was not refused: %+v", out)
	}
	if err := rt.ensureSessionProjectActive(id); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("gate = %v, want ErrProjectMismatch", err)
	}

	// Back in its own project the gate lets it through.
	if _, err := rt.SetWorkspaceRoot(home); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	if err := rt.ensureSessionProjectActive(id); err != nil {
		t.Fatalf("gate refused a conversation in its own project: %v", err)
	}
}

func TestAnUnboundSessionIsNotGated(t *testing.T) {
	rt := boot(t)
	sess, err := rt.Sessions().Create(t.Context(), "老对话")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := rt.ensureSessionProjectActive(sess.ID); err != nil {
		t.Fatalf("a session with no project was refused: %v", err)
	}
	if err := rt.ensureSessionProjectActive(""); err != nil {
		t.Fatalf("an empty session id was refused: %v", err)
	}
}

func TestABackgroundTaskIsRefusedWhenItBelongsToAnotherProject(t *testing.T) {
	rt := boot(t)

	err := rt.ensureTaskProjectActive(taskhub.Task{ID: "t1", ProjectID: "proj_x", ProjectRoot: t.TempDir()})
	if !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("gate = %v, want ErrProjectMismatch", err)
	}
	if err := rt.ensureTaskProjectActive(taskhub.Task{ID: "t2", ProjectRoot: rt.WorkspaceRoot()}); err != nil {
		t.Fatalf("a task in the current project was refused: %v", err)
	}
	if err := rt.ensureTaskProjectActive(taskhub.Task{ID: "t3"}); err != nil {
		t.Fatalf("a task with no project was refused: %v", err)
	}
}

func TestATaskStartedInASessionInheritsItsProject(t *testing.T) {
	rt := boot(t)
	if rt.taskHub == nil {
		t.Fatal("no task hub")
	}
	svc := &AppService{rt: rt}
	res := svc.NewSession("对话")
	id, _ := res["id"].(string)
	activeID, activeRoot := rt.ActiveProject()

	// The runner is not set to anything useful here; the task is queued and
	// fails, which does not matter: what matters is what it was filed under.
	tk, err := rt.taskHub.Start("manual", id, "整理日志")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if tk.ProjectID != activeID || tk.ProjectRoot != activeRoot {
		t.Fatalf("task project = %q / %q, want %q / %q", tk.ProjectID, tk.ProjectRoot, activeID, activeRoot)
	}
	got, err := rt.taskHub.Get(tk.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectID != activeID {
		t.Fatalf("reloaded task project = %q", got.ProjectID)
	}
	_ = rt.taskHub.Cancel(tk.ID)
}
