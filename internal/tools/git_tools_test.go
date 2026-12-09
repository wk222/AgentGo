package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.name", "AgentGo Test"},
		{"config", "user.email", "agentgo@example.test"},
	} {
		stdout, stderr, err := runGitCommand(context.Background(), root, args...)
		if err != nil {
			t.Fatalf("git %v: %v stdout=%q stderr=%q", args, err, stdout, stderr)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if stdout, stderr, err := runGitCommand(context.Background(), root, "add", "base.txt"); err != nil {
		t.Fatalf("git add: %v stdout=%q stderr=%q", err, stdout, stderr)
	}
	if stdout, stderr, err := runGitCommand(context.Background(), root, "commit", "-m", "initial"); err != nil {
		t.Fatalf("git commit: %v stdout=%q stderr=%q", err, stdout, stderr)
	}
	return root
}

func TestGitStatusStructuredEntries(t *testing.T) {
	root := initGitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := inspectGitStatus(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Clean || got.UnstagedCount != 1 || got.UntrackedCount != 1 || len(got.Entries) != 2 {
		t.Fatalf("unexpected structured status: %+v", got)
	}
}

func TestGitDiffReportsStatAndPatch(t *testing.T) {
	root := initGitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := inspectGitDiff(context.Background(), root, gitDiffInput{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Empty || got.Files != 1 || got.Added != 1 || got.Removed != 1 {
		t.Fatalf("unexpected diff stats: %+v stat=%q", got, got.Stat)
	}
	if !strings.Contains(got.Patch, "-base") || !strings.Contains(got.Patch, "+changed") {
		t.Fatalf("patch missing expected lines: %q", got.Patch)
	}
}

func TestGitCommitStagesOnlyExplicitFiles(t *testing.T) {
	root := initGitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "two.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := commitGitChanges(context.Background(), root, gitCommitInput{Message: "add one", Files: []string{"one.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Commit == "" || len(got.Files) != 1 || got.Files[0] != "one.txt" {
		t.Fatalf("unexpected commit output: %+v", got)
	}
	st, err := inspectGitStatus(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Clean || st.UntrackedCount != 1 || st.Entries[0].Path != "two.txt" {
		t.Fatalf("unrelated file was committed or status malformed: %+v", st)
	}
}

func TestGitCommitRejectsUnlistedPreStagedFile(t *testing.T) {
	root := initGitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runGitCommand(context.Background(), root, "add", "staged.txt"); err != nil {
		t.Fatalf("seed staged file: %v %s", err, stderr)
	}
	_, err := commitGitChanges(context.Background(), root, gitCommitInput{Message: "add one", Files: []string{"one.txt"}})
	if err == nil || !strings.Contains(err.Error(), "already staged") {
		t.Fatalf("want pre-staged refusal, got %v", err)
	}
}
