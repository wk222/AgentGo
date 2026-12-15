package bridge

import (
	"context"
	"errors"
	"testing"

	"agentgo/internal/taskhub"
)

// bindProject files a session under root and makes root a known project.
func bindProject(t *testing.T, rt *Runtime, sessionID, root string) {
	t.Helper()
	if _, err := rt.projects.EnsureForRoot(context.Background(), root, ""); err != nil {
		t.Fatalf("register project: %v", err)
	}
	if err := rt.Sessions().SetProject(context.Background(), sessionID, "proj-"+root, root); err != nil {
		t.Fatalf("bind session: %v", err)
	}
}

func TestATurnMayRunInItsOwnProjectWhenTheCallerSelectsIt(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	res := svc.NewSession("对话")
	id, _ := res["id"].(string)
	active := rt.WorkspaceRoot()
	other := t.TempDir()
	bindProject(t, rt, id, other)

	// Without an explicit choice the old gate still applies.
	if _, err := rt.resolveTurnProject(id, "", false); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("implicit run = %v, want ErrProjectMismatch", err)
	}
	// Selecting the conversation's own project for this turn is allowed and
	// returns the root the run must be scoped to.
	root, err := rt.resolveTurnProject(id, other, false)
	if err != nil || !sameWorkspacePath(root, other) {
		t.Fatalf("explicit own project = %q, %v", root, err)
	}
	// The desktop's interactive path may do the same from the stored binding
	// without the client naming a path.
	root, err = rt.resolveTurnProject(id, "", true)
	if err != nil || !sameWorkspacePath(root, other) {
		t.Fatalf("interactive binding = %q, %v", root, err)
	}
	// Naming a different folder is not: the request cannot rebind a conversation
	// to an arbitrary directory.
	if _, err := rt.resolveTurnProject(id, t.TempDir(), false); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("arbitrary folder = %v, want ErrProjectMismatch", err)
	}
	// Asking for the active folder while the conversation belongs elsewhere is
	// just another mismatched choice, not a way around the binding.
	if _, err := rt.resolveTurnProject(id, active, false); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("active folder for a conversation bound elsewhere = %v, want ErrProjectMismatch", err)
	}

	// A conversation filed under the active project needs no override.
	res2 := svc.NewSession("当前项目对话")
	id2, _ := res2["id"].(string)
	if root, err := rt.resolveTurnProject(id2, active, false); err != nil || root != "" {
		t.Fatalf("active project = %q, %v; want no override", root, err)
	}
}

func TestOnlyManualTasksMayRunInAnotherProject(t *testing.T) {
	rt := boot(t)
	other := t.TempDir()
	if _, err := rt.projects.EnsureForRoot(context.Background(), other, ""); err != nil {
		t.Fatal(err)
	}

	root, err := rt.authorizeTaskProject(taskhub.Task{Kind: "manual", ProjectRoot: other})
	if err != nil || !sameWorkspacePath(root, other) {
		t.Fatalf("manual task = %q, %v", root, err)
	}
	for _, kind := range []string{"cron", "trigger", "wake", "swarm"} {
		if _, err := rt.authorizeTaskProject(taskhub.Task{Kind: kind, ProjectRoot: other}); !errors.Is(err, ErrProjectMismatch) {
			t.Fatalf("%s task in another project = %v, want ErrProjectMismatch", kind, err)
		}
	}
	if _, err := rt.authorizeTaskProject(taskhub.Task{Kind: "manual", ProjectRoot: t.TempDir()}); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("an unregistered folder = %v, want ErrProjectMismatch", err)
	}
}

func TestAManualTaskCannotContradictItsSessionsProject(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	res := svc.NewSession("对话")
	id, _ := res["id"].(string)
	other := t.TempDir()
	bindProject(t, rt, id, other)

	third := t.TempDir()
	if _, err := rt.projects.EnsureForRoot(context.Background(), third, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.authorizeTaskProject(taskhub.Task{Kind: "manual", SessionID: id, ProjectRoot: third}); !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("task contradicting its session = %v, want ErrProjectMismatch", err)
	}
}
