package projects

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"agentgo/internal/workspace"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s, err := Open(conn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return s
}

func TestEnsureForRootCreatesOnceAndKeepsTheName(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	dir := t.TempDir()

	first, err := s.EnsureForRoot(ctx, dir, "")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	// The stored root is normalized (links and 8.3 short names resolved), so
	// it need not spell the input the same way — it must name the same folder.
	if first.ID == "" || !workspace.SamePath(first.Root, dir) {
		t.Fatalf("unexpected project: %+v", first)
	}
	if first.Name != filepath.Base(dir) {
		t.Fatalf("name = %q, want the folder name %q", first.Name, filepath.Base(dir))
	}

	// A rename survives the next open: the name is the person's, not derived.
	if err := s.Rename(ctx, first.ID, "我的项目"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	again, err := s.EnsureForRoot(ctx, dir, "别的名字")
	if err != nil {
		t.Fatalf("ensure again: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("id changed: %q -> %q", first.ID, again.ID)
	}
	if again.Name != "我的项目" {
		t.Fatalf("name = %q, want the renamed one", again.Name)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list has %d projects, want 1", len(list))
	}
}

func TestEnsureForRootTreatsSpellingsAsOneProject(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	dir := t.TempDir()

	base, err := s.EnsureForRoot(ctx, dir, "")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	spellings := []string{
		dir + string(os.PathSeparator),  // trailing separator
		filepath.Join(dir, "sub", ".."), // lexical detour
		filepath.Join(dir, ".", ""),     // dot segment
	}
	if runtime.GOOS == "windows" {
		spellings = append(spellings, strings.ToUpper(dir)) // another letter case
	}
	for _, sp := range spellings {
		got, err := s.EnsureForRoot(ctx, sp, "")
		if err != nil {
			t.Fatalf("ensure %q: %v", sp, err)
		}
		if got.ID != base.ID {
			t.Fatalf("%q became project %q, want %q", sp, got.ID, base.ID)
		}
	}
	list, _ := s.List(ctx)
	if len(list) != 1 {
		t.Fatalf("list has %d projects, want 1", len(list))
	}
}

func TestEnsureForRootRejectsWhatIsNotAFolder(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)

	if _, err := s.EnsureForRoot(ctx, filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("a missing folder became a project")
	}
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := s.EnsureForRoot(ctx, file, ""); err == nil {
		t.Fatal("a file became a project")
	}
	if _, err := s.EnsureForRoot(ctx, "  ", ""); err == nil {
		t.Fatal("an empty path became a project")
	}
}

func TestListIsMostRecentlyOpenedFirst(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a, err := s.EnsureForRoot(ctx, t.TempDir(), "a")
	if err != nil {
		t.Fatalf("ensure a: %v", err)
	}
	b, err := s.EnsureForRoot(ctx, t.TempDir(), "b")
	if err != nil {
		t.Fatalf("ensure b: %v", err)
	}

	list, _ := s.List(ctx)
	if len(list) != 2 || list[0].ID != b.ID {
		t.Fatalf("expected b first, got %+v", list)
	}
	if err := s.Touch(ctx, a.ID); err != nil {
		t.Fatalf("touch: %v", err)
	}
	list, _ = s.List(ctx)
	if list[0].ID != a.ID {
		t.Fatalf("expected a first after touch, got %+v", list)
	}
}

func TestFindGetRenameDelete(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	dir := t.TempDir()
	p, err := s.EnsureForRoot(ctx, dir, "one")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}

	found, ok, err := s.FindByRoot(ctx, dir)
	if err != nil || !ok || found.ID != p.ID {
		t.Fatalf("find by root: %+v ok=%v err=%v", found, ok, err)
	}
	// A folder that is gone still resolves: a project outlives its directory.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok, _ := s.FindByRoot(ctx, dir); !ok {
		t.Fatal("find by root lost a project whose folder was deleted")
	}

	if _, err := s.Get(ctx, p.ID); err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, err := s.Get(ctx, "proj_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing = %v, want ErrNotFound", err)
	}
	if err := s.Rename(ctx, p.ID, "   "); err == nil {
		t.Fatal("an empty name was accepted")
	}
	if err := s.Rename(ctx, "proj_missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename missing = %v, want ErrNotFound", err)
	}
	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := s.Delete(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v, want ErrNotFound", err)
	}
	if _, ok, _ := s.FindByRoot(ctx, dir); ok {
		t.Fatal("a deleted project is still found by root")
	}
}
