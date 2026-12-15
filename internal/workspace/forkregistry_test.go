package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func setupRegistry(t *testing.T) (*ForkRegistry, string) {
	t.Helper()
	base, parent := setupCOWBase(t)
	return NewForkRegistry(base, parent), base
}

func TestForkRegistryAllocatesLazilyAndReuses(t *testing.T) {
	reg, _ := setupRegistry(t)
	if got := reg.Peek("s1"); got != nil {
		t.Fatalf("peek before allocation = %+v, want nil", got)
	}
	f1, err := reg.ForkFor("s1")
	if err != nil {
		t.Fatal(err)
	}
	f2, err := reg.ForkFor("s1")
	if err != nil {
		t.Fatal(err)
	}
	if f1 != f2 {
		t.Error("second ForkFor must return the same fork")
	}
	// a different session gets its own copy
	other, err := reg.ForkFor("s2")
	if err != nil {
		t.Fatal(err)
	}
	if other.Dir == f1.Dir {
		t.Error("sessions must not share a fork dir")
	}
}

func TestForkRegistryReopensSurvivingFork(t *testing.T) {
	reg, base := setupRegistry(t)
	f1, err := reg.ForkFor("s1")
	if err != nil {
		t.Fatal(err)
	}
	// write session work into the fork, then simulate a restart with a fresh registry
	if err := os.WriteFile(filepath.Join(f1.Dir, "work.txt"), []byte("unmerged"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg2 := NewForkRegistry(base, reg.parent)
	f2, err := reg2.ForkFor("s1")
	if err != nil {
		t.Fatal(err)
	}
	if f2.Dir != f1.Dir {
		t.Errorf("reopened fork dir = %q, want %q", f2.Dir, f1.Dir)
	}
	if _, err := os.Stat(filepath.Join(f2.Dir, "work.txt")); err != nil {
		t.Error("surviving work must still be there after re-open")
	}
}

func TestForkRegistryDropsStaleForkWhenBaseMoved(t *testing.T) {
	reg, _ := setupRegistry(t)
	if _, err := reg.ForkFor("s1"); err != nil {
		t.Fatal(err)
	}
	// workspace moved: a fork of the old tree must not come back
	otherBase := t.TempDir()
	reg2 := NewForkRegistry(otherBase, reg.parent)
	f, err := reg2.ForkFor("s1")
	if err != nil {
		t.Fatal(err)
	}
	if f.Base != otherBase {
		// NormalizeRoot canonicalizes; compare against canonical form
		want, _ := NormalizeRoot(otherBase)
		if f.Base != want {
			t.Errorf("fork base = %q, want %q", f.Base, want)
		}
	}
}

func TestForkRegistryForgetClearsHandles(t *testing.T) {
	reg, _ := setupRegistry(t)
	if _, err := reg.ForkFor("s1"); err != nil {
		t.Fatal(err)
	}
	reg.Forget("s1")
	// after a merge+remove cycle the fork dir is gone; Peek resurrects from disk
	// only when it still exists — here it does, because Forget does not delete.
	// The important part: no panic, no error, and ForkFor still works.
	if _, err := reg.ForkFor("s1"); err != nil {
		t.Fatal(err)
	}
}
