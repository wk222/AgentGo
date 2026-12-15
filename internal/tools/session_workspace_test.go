package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/governance"
)

func TestWorkspaceRootForPrefersSessionOverride(t *testing.T) {
	ctx := context.Background()
	if got := workspaceRootFor(ctx, "/base"); got != "/base" {
		t.Errorf("no override: got %q", got)
	}
	ctx = WithSessionWorkspace(ctx, "/fork")
	if got := workspaceRootFor(ctx, "/base"); got != "/fork" {
		t.Errorf("with override: got %q", got)
	}
	// blank roots are ignored
	ctx = WithSessionWorkspace(context.Background(), "  ")
	if _, ok := SessionWorkspaceFrom(ctx); ok {
		t.Error("blank root must not register")
	}
}

func TestWorkspaceRootForPrefersForkThenRunProjectThenDefault(t *testing.T) {
	ctx := governance.WithWorkspaceRoot(context.Background(), "/project")
	if got := workspaceRootFor(ctx, "/base"); got != "/project" {
		t.Fatalf("run project = %q, want /project", got)
	}
	ctx = WithSessionWorkspace(ctx, "/fork")
	if got := workspaceRootFor(ctx, "/base"); got != "/fork" {
		t.Fatalf("the session fork must win, got %q", got)
	}
}

func TestReadWorkspaceFileFollowsSessionFork(t *testing.T) {
	base := t.TempDir()
	fork := t.TempDir()
	write := func(dir, rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(base, "note.txt", "base version")
	write(fork, "note.txt", "fork version")

	r := NewRegistry()
	if err := registerWorkspaceCodeTools(r, base); err != nil {
		t.Fatal(err)
	}
	input := `{"path":"note.txt"}`

	// no override: the base content answers
	res, err := r.InvokeJSON(context.Background(), "read_workspace_file", input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, "base version") {
		t.Errorf("base read = %s", res)
	}

	// with override: the fork content answers, unchanged tool surface
	ctx := WithSessionWorkspace(context.Background(), fork)
	res, err = r.InvokeJSON(ctx, "read_workspace_file", input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, "fork version") {
		t.Errorf("fork read = %s", res)
	}
}

func TestListWorkspaceDirFollowsSessionFork(t *testing.T) {
	base := t.TempDir()
	fork := t.TempDir()
	if err := os.WriteFile(filepath.Join(fork, "only-in-fork.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry()
	if err := registerListWorkspace(r, base); err != nil {
		t.Fatal(err)
	}
	ctx := WithSessionWorkspace(context.Background(), fork)
	res, err := r.InvokeJSON(ctx, "list_workspace_dir", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, "only-in-fork.txt") {
		t.Errorf("list = %s", res)
	}
}
