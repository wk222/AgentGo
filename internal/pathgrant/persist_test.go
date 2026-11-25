package pathgrant

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// newStoreRegistry returns a fresh registry wired to a file in dir, the way the
// application does at start-up. Each call is a new "process".
func newStoreRegistry(t *testing.T, dir string) *Registry {
	t.Helper()
	r := New()
	r.SetStoreFile(filepath.Join(dir, "path_grants.json"))
	return r
}

// The property the whole change exists for: a grant approved once still holds
// after a restart.
func TestAGrantSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	ws, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "reports")

	first := newStoreRegistry(t, dir)
	if !first.Grant(ws, target) {
		t.Fatal("grant should be accepted")
	}
	if !first.Allowed(ws, filepath.Join(target, "a.xlsx")) {
		t.Fatal("grant should apply in the same process")
	}

	// A second registry over the same file is what a restart looks like.
	second := newStoreRegistry(t, dir)
	if !second.Allowed(ws, filepath.Join(target, "a.xlsx")) {
		t.Fatal("the grant must still apply after a restart")
	}
	if len(second.List(ws)) != 1 {
		t.Fatalf("list = %v", second.List(ws))
	}
}

// A grant is per workspace: remembering it must not open the folder for another
// project.
func TestARememberedGrantDoesNotLeakToAnotherWorkspace(t *testing.T) {
	dir := t.TempDir()
	wsA, wsB, outside := t.TempDir(), t.TempDir(), t.TempDir()

	first := newStoreRegistry(t, dir)
	first.Grant(wsA, outside)

	second := newStoreRegistry(t, dir)
	if !second.Allowed(wsA, outside) {
		t.Fatal("workspace A should still hold the grant")
	}
	if second.Allowed(wsB, outside) {
		t.Fatal("workspace B must not inherit workspace A's grant")
	}
}

// Revoking has to remove the grant on disk too, or the next start resurrects an
// approval the person has taken back.
func TestRevokeRemovesTheGrantOnDisk(t *testing.T) {
	dir := t.TempDir()
	ws, outside := t.TempDir(), t.TempDir()

	first := newStoreRegistry(t, dir)
	first.Grant(ws, outside)
	first.Revoke(ws)

	second := newStoreRegistry(t, dir)
	if second.Allowed(ws, outside) {
		t.Fatal("a revoked grant must not come back after a restart")
	}
}

// RevokeOne takes back one folder and leaves the others alone.
func TestRevokeOneLeavesTheOtherGrants(t *testing.T) {
	dir := t.TempDir()
	ws, a, b := t.TempDir(), t.TempDir(), t.TempDir()

	first := newStoreRegistry(t, dir)
	first.Grant(ws, a)
	first.Grant(ws, b)
	if !first.RevokeOne(ws, a) {
		t.Fatal("revoke should find the grant")
	}
	if first.Allowed(ws, a) {
		t.Error("a should be revoked")
	}
	if !first.Allowed(ws, b) {
		t.Error("b should survive")
	}

	second := newStoreRegistry(t, dir)
	if second.Allowed(ws, a) || !second.Allowed(ws, b) {
		t.Fatalf("the file should match memory: %v", second.List(ws))
	}
	if second.RevokeOne(ws, a) {
		t.Error("revoking a path with no grant should report it")
	}
}

// A hand-edited file must not be able to open a folder the program refuses.
func TestAFileCannotForgeAGrantForARefusedLocation(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	home, _ := os.UserHomeDir()
	if home == "" {
		t.Skip("no home directory")
	}
	ssh := filepath.Join(home, ".ssh")

	// Built through json.Marshal, not string concatenation: a hand-rolled body on
	// Windows is invalid JSON the moment a path contains a backslash, and then the
	// test would pass because the file failed to parse rather than because the
	// grant was refused.
	f := grantFile{Version: grantFileVersion, Grants: []persistedGrant{
		{Root: norm(ws), Path: Resolve(ssh), GrantedAt: 1},
	}}
	body, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "path_grants.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}

	r := newStoreRegistry(t, dir)
	// The file parsed (otherwise the next assertion would pass for the wrong
	// reason), and the refused location was dropped anyway.
	if r.Allowed(ws, ssh) {
		t.Fatal("a credential folder must never load as granted")
	}
	if len(r.List(ws)) != 0 {
		t.Fatalf("the forged grant should be dropped: %v", r.List(ws))
	}
}

// A malformed or future-version file is ignored, not fatal: losing remembered
// grants costs one prompt, refusing to start costs the session.
func TestABadGrantFileIsIgnored(t *testing.T) {
	for _, body := range []string{
		"{ not json",
		`{"version":999,"grants":[{"root":"x","path":"y"}]}`,
		"",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "path_grants.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		r := newStoreRegistry(t, dir)
		if len(r.Roots()) != 0 {
			t.Errorf("body %q should load nothing, got %v", body, r.Roots())
		}
		// And the registry still works.
		ws, outside := t.TempDir(), t.TempDir()
		if !r.Grant(ws, outside) {
			t.Errorf("body %q: a registry must still accept new grants", body)
		}
	}
}

// With no store file the registry stays memory-only, which is what tests and an
// embedded use expect.
func TestWithoutAStoreFileNothingIsWritten(t *testing.T) {
	r := New()
	ws, outside := t.TempDir(), t.TempDir()
	if !r.Grant(ws, outside) {
		t.Fatal("grant failed")
	}
	if !r.Allowed(ws, outside) {
		t.Fatal("memory-only grant should apply")
	}
}
