package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No file is the normal first run, not an error: the caller's fallback is the built-in list.
func TestAMissingManifestIsNotAnError(t *testing.T) {
	m, err := LoadManifest(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("a missing file must not error: %v", err)
	}
	if len(m.Plugins) != 0 || m.Source != "" {
		t.Fatalf("m = %+v", m)
	}
	// An empty path is the same case: no data directory yet.
	if _, err := LoadManifest(""); err != nil {
		t.Fatalf("an empty path must not error: %v", err)
	}
}

// A file that exists but cannot be parsed must be reported. Silently ignoring it would run a
// composition nobody wrote, and the person would have no way to know their edits did nothing.
func TestABrokenManifestIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadManifest(path)
	if err == nil {
		t.Fatal("a broken manifest was accepted")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("the error must name the file: %v", err)
	}
}

// Two entries for one plugin would make "is it disabled" answerable two ways.
func TestADuplicateNameIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins.json")
	body := `{"plugins":[{"name":"a"},{"name":"a"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadManifest(path)
	if err == nil || !strings.Contains(err.Error(), "repeats") {
		t.Fatalf("err = %v, want a duplicate complaint", err)
	}
	// And an entry with no name.
	body = `{"plugins":[{"disabled":true}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("an unnamed entry was accepted")
	}
}

// Disabled and Settings are the two things a manifest does, so both must read back exactly.
func TestTheManifestAnswersDisabledAndSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins.json")
	body := `{"version":1,"plugins":[
	  {"name":"rekit","settings":{"depth":3,"mode":"fast"}},
	  {"name":"browser","disabled":true,"note":"off for now"}
	]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Disables("browser") {
		t.Error("browser should read as disabled")
	}
	if m.Disables("rekit") {
		t.Error("rekit has no disabled flag and must not read as disabled")
	}
	// An unknown plugin is not disabled: absence is not a decision.
	if m.Disables("not-in-the-file") {
		t.Error("an absent plugin must not read as disabled")
	}
	s := m.Settings("rekit")
	if s["mode"] != "fast" {
		t.Errorf("settings = %v", s)
	}
	// Numbers round-trip as float64 through encoding/json; that is the documented behaviour and a
	// plugin reading an int should convert rather than assume.
	if s["depth"] != float64(3) {
		t.Errorf("depth = %v (%T)", s["depth"], s["depth"])
	}
	if got := m.Names(); len(got) != 2 || got[0] != "rekit" || got[1] != "browser" {
		t.Errorf("names = %v, want file order", got)
	}
}

// A manifest copied from another install names plugins this build lacks. Reporting that is the
// difference between "it did nothing" and "it is not here".
func TestMissingNamesTheEntriesThisBuildLacks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins.json")
	body := `{"plugins":[{"name":"a"},{"name":"gone"},{"name":"b"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	missing := m.Missing([]string{"a", "b"})
	if len(missing) != 1 || missing[0] != "gone" {
		t.Fatalf("missing = %v", missing)
	}
	if got := m.Missing([]string{"a", "b", "gone"}); len(got) != 0 {
		t.Fatalf("nothing should be missing: %v", got)
	}
}

// Saving writes a file that reads back identically, creating the directory, and does not leave the
// temporary file behind.
func TestSaveRoundTripsAndCleansUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data")
	path := filepath.Join(dir, ManifestFileName)

	m := Manifest{Plugins: []ManifestEntry{
		{Name: "rekit", Settings: map[string]any{"mode": "fast"}},
		{Name: "browser", Disabled: true},
	}}
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("the temporary file was left behind")
	}
	back, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Plugins) != 2 || back.Plugins[0].Name != "rekit" || !back.Plugins[1].Disabled {
		t.Fatalf("round trip lost something: %+v", back.Plugins)
	}
}

// A failed write must not replace a good file with a partial one: the temp file is written first and
// renamed, so the old file survives.
func TestAFailedSaveLeavesTheOldFileIntact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ManifestFileName)
	good := Manifest{Plugins: []ManifestEntry{{Name: "keep-me"}}}
	if err := good.Save(path); err != nil {
		t.Fatal(err)
	}
	// Make the destination unwritable by replacing the temp path with a directory: the write fails
	// before the rename, so the original must still be there.
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	bad := Manifest{Plugins: []ManifestEntry{{Name: "other"}}}
	if err := bad.Save(path); err == nil {
		t.Fatal("saving over a directory-as-temp should fail")
	}
	back, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Plugins) != 1 || back.Plugins[0].Name != "keep-me" {
		t.Fatalf("the good file was damaged: %+v", back.Plugins)
	}
}

// The version is written even when the caller did not set it, so a reader can tell what format it
// holds.
func TestSaveStampsTheVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), ManifestFileName)
	if err := (Manifest{}).Save(path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["version"] != float64(1) {
		t.Fatalf("version = %v, want 1", raw["version"])
	}
}
