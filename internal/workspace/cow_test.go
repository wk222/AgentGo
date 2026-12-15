package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func setupCOWBase(t *testing.T) (base, parent string) {
	t.Helper()
	root := t.TempDir()
	base = filepath.Join(root, "base")
	parent = filepath.Join(root, "forks")
	if err := os.MkdirAll(filepath.Join(base, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "alpha")
	write("sub/b.txt", "bravo")
	write("gone.txt", "will be deleted")
	// noise dirs must not be copied
	if err := os.MkdirAll(filepath.Join(base, ".git", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, ".git", "objects", "x"), []byte("gitdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "node_modules", "dep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "node_modules", "dep", "index.js"), []byte("module"), 0o644); err != nil {
		t.Fatal(err)
	}
	return base, parent
}

func TestForkCOWCopiesWorkspaceWithoutNoise(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a.txt", "sub/b.txt", "gone.txt"} {
		if _, err := os.Stat(filepath.Join(fork.Dir, rel)); err != nil {
			t.Errorf("fork missing %s: %v", rel, err)
		}
	}
	for _, rel := range []string{".git", "node_modules"} {
		if _, err := os.Stat(filepath.Join(fork.Dir, rel)); !os.IsNotExist(err) {
			t.Errorf("fork should not contain %s", rel)
		}
	}
	if fork.Strategy != "reflink" && fork.Strategy != "copy" {
		t.Errorf("unexpected strategy %q", fork.Strategy)
	}
}

func TestForkCOWRejectsParentInsideBase(t *testing.T) {
	base, _ := setupCOWBase(t)
	if _, err := ForkCOW(base, filepath.Join(base, "forks"), "s1"); err == nil {
		t.Fatal("expected error for parent inside base")
	}
}

func TestCOWDiffClassifiesChanges(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	// fork edits: modify a.txt, delete gone.txt, add new.txt
	if err := os.WriteFile(filepath.Join(fork.Dir, "a.txt"), []byte("alpha-edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fork.Dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fork.Dir, "new.txt"), []byte("brand new"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := fork.Diff()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]COWChangeKind{}
	for _, c := range diff {
		kinds[c.Path] = c.Kind
	}
	if kinds["a.txt"] != COWModified {
		t.Errorf("a.txt = %q, want modified (diff: %+v)", kinds["a.txt"], diff)
	}
	if kinds["gone.txt"] != COWDeleted {
		t.Errorf("gone.txt = %q, want deleted", kinds["gone.txt"])
	}
	if kinds["new.txt"] != COWAdded {
		t.Errorf("new.txt = %q, want added", kinds["new.txt"])
	}
	if _, touched := kinds["sub/b.txt"]; touched {
		t.Errorf("untouched file sub/b.txt must not appear in diff")
	}
}

func TestCOWDiffDetectsConflict(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	// both sides move a.txt
	if err := os.WriteFile(filepath.Join(fork.Dir, "a.txt"), []byte("fork version"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "a.txt"), []byte("base version"), 0o644); err != nil {
		t.Fatal(err)
	}
	// base alone moves sub/b.txt
	if err := os.WriteFile(filepath.Join(base, "sub", "b.txt"), []byte("base moved"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := fork.Diff()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]COWChangeKind{}
	for _, c := range diff {
		kinds[c.Path] = c.Kind
	}
	if kinds["a.txt"] != COWConflict {
		t.Errorf("a.txt = %q, want conflict", kinds["a.txt"])
	}
	if kinds["sub/b.txt"] != COWBaseMoved {
		t.Errorf("sub/b.txt = %q, want base_moved", kinds["sub/b.txt"])
	}
}

func TestCOWMergeAppliesAndSkipsConflicts(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, rel, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(fork.Dir, "a.txt", "fork a")
	write(fork.Dir, "new.txt", "fork new")
	if err := os.Remove(filepath.Join(fork.Dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	write(base, "gone.txt", "base still editing") // conflict: fork deleted, base moved
	write(base, "a.txt", "base a")                // conflict: both moved

	res, err := fork.Merge()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 2 {
		t.Errorf("conflicts = %+v, want 2 (a.txt, gone.txt)", res.Conflicts)
	}
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(base, rel))
		if err != nil {
			return "<missing>"
		}
		return string(raw)
	}
	if got := read("new.txt"); got != "fork new" {
		t.Errorf("new.txt = %q after merge", got)
	}
	if got := read("a.txt"); got != "base a" {
		t.Errorf("a.txt = %q after merge; conflict must not overwrite base", got)
	}
	if got := read("gone.txt"); got != "base still editing" {
		t.Errorf("gone.txt = %q after merge; conflict must not delete base file", got)
	}
}

func TestCOWMergeCleanForkAppliesEverything(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fork.Dir, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fork.Dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	res, err := fork.Merge()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if len(res.Applied) != 2 {
		t.Errorf("applied = %+v, want 2", res.Applied)
	}
	raw, err := os.ReadFile(filepath.Join(base, "a.txt"))
	if err != nil || string(raw) != "edited" {
		t.Errorf("a.txt = %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(base, "gone.txt")); !os.IsNotExist(err) {
		t.Error("gone.txt should be deleted in base")
	}
	// merge is idempotent for applied paths: second merge applies nothing new
	res2, err := fork.Merge()
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Applied) != 0 {
		t.Errorf("second merge applied %+v, want empty", res2.Applied)
	}
}

func TestCOWForkRemoveLeavesBaseIntact(t *testing.T) {
	base, parent := setupCOWBase(t)
	fork, err := ForkCOW(base, parent, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := fork.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fork.Dir); !os.IsNotExist(err) {
		t.Error("fork dir should be gone")
	}
	if _, err := os.Stat(filepath.Join(base, "a.txt")); err != nil {
		t.Error("base must survive fork removal")
	}
}
