package bridge

import (
	"os"
	"sort"
	"strings"
	"testing"

	"agentgo/internal/plugin"
)

// names is a set of the returned list, for order-insensitive comparison.
func names(list []string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, n := range list {
		out[n] = true
	}
	return out
}

// The manifest is a fourth way to keep a plugin out, and it has to be read at boot. Without this the
// file would parse, appear in --dump, and change nothing — the worst kind of feature.
func TestTheManifestDisablesAPlugin(t *testing.T) {
	dir := t.TempDir()
	m := plugin.Manifest{Version: 1, Plugins: []plugin.ManifestEntry{
		{Name: "rekit", Disabled: true},
		{Name: "officedoc"},
	}}
	if err := m.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	got := names(disabledPlugins(dir))
	if !got["rekit"] {
		t.Fatalf("rekit is disabled in the manifest but not reported: %v", disabledPlugins(dir))
	}
	if got["officedoc"] {
		t.Fatal("an entry without the flag must not be disabled")
	}
}

// A broken manifest must not take the app down: the built-in list runs, and the reason is logged. A
// plugin list is not worth refusing to start over.
func TestABrokenManifestDoesNotStopTheBoot(t *testing.T) {
	dir := t.TempDir()
	path := plugin.ManifestPath(dir)
	if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	// It must return without panicking, and without claiming anything is disabled from the broken file.
	got := disabledPlugins(dir)
	for _, n := range got {
		if n == "rekit" {
			t.Fatal("a broken manifest produced a disable entry")
		}
	}
}

// All three sources are unioned. A plugin turned off in any of them stays off, so precedence only
// affects explaining why, not whether.
func TestAllDisableSourcesAreUnioned(t *testing.T) {
	dir := t.TempDir()
	m := plugin.Manifest{Plugins: []plugin.ManifestEntry{{Name: "from-manifest", Disabled: true}}}
	if err := m.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath(dir), []byte(`{"plugins":{"disabled":["from-config"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTGO_PLUGINS_DISABLE", "from-env")

	got := names(disabledPlugins(dir))
	for _, want := range []string{"from-env", "from-manifest", "from-config"} {
		if !got[want] {
			t.Fatalf("%s missing from %v; all three sources must be unioned", want, disabledPlugins(dir))
		}
	}
}

// No file, no data directory: nothing is disabled, and nothing panics.
func TestNoManifestDisablesNothing(t *testing.T) {
	if got := disabledPlugins(t.TempDir()); len(got) != 0 {
		t.Fatalf("got %v, want nothing", got)
	}
	if got := disabledPlugins(""); len(got) != 0 {
		t.Fatalf("an empty data dir returned %v", got)
	}
}

// The dump has to name the manifest in effect and the entries this build lacks, because that is the
// question someone runs it to answer.
func TestTheDumpNamesTheManifestAndWhatIsMissing(t *testing.T) {
	s := NewAppService(nil)
	defer s.Close()
	dir := t.TempDir()
	s.rt.dataDir = dir
	m := plugin.Manifest{Plugins: []plugin.ManifestEntry{
		{Name: "eino"},
		{Name: "not-in-this-build"},
	}}
	if err := m.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}

	out := s.PluginDump()
	if out["manifest_path"] != plugin.ManifestPath(dir) {
		t.Errorf("manifest_path = %v", out["manifest_path"])
	}
	missing, _ := out["manifest_missing"].([]string)
	if len(missing) != 1 || missing[0] != "not-in-this-build" {
		t.Fatalf("manifest_missing = %v", missing)
	}

	text := s.PluginDumpText()
	if !contains(text, "清单:") {
		t.Errorf("text form does not name the manifest:\n%s", text)
	}
	if !contains(text, "not-in-this-build") {
		t.Errorf("text form does not name the missing entry:\n%s", text)
	}
}

// Writing a manifest must carry over what someone configured: regenerating is how you get a file to
// edit, not a way to lose the edits you already made.
func TestWritingTheManifestKeepsExistingSettingsAndFlags(t *testing.T) {
	s := NewAppService(nil)
	defer s.Close()
	dir := t.TempDir()
	s.rt.dataDir = dir
	path := plugin.ManifestPath(dir)

	before := plugin.Manifest{Version: 1, Plugins: []plugin.ManifestEntry{
		{Name: "eino", Settings: map[string]any{"mode": "fast"}, Note: "tuned"},
	}}
	if err := before.Save(path); err != nil {
		t.Fatal(err)
	}

	got, err := s.WritePluginManifest()
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Errorf("wrote %q, want %q", got, path)
	}
	after, err := plugin.LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := after.Entry("eino")
	if !ok {
		t.Fatalf("eino missing from the regenerated manifest: %v", after.Names())
	}
	if e.Settings["mode"] != "fast" || e.Note != "tuned" {
		t.Fatalf("existing entry lost its settings: %+v", e)
	}
}

// An entry for a plugin this build does not have must survive regeneration: the manifest may travel
// between installs, and dropping the entry would silently delete the other machine's composition.
func TestRegeneratingKeepsEntriesThisBuildLacks(t *testing.T) {
	s := NewAppService(nil)
	defer s.Close()
	dir := t.TempDir()
	s.rt.dataDir = dir
	path := plugin.ManifestPath(dir)

	before := plugin.Manifest{Plugins: []plugin.ManifestEntry{
		{Name: "eino"},
		{Name: "other-install-only", Disabled: true},
	}}
	if err := before.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WritePluginManifest(); err != nil {
		t.Fatal(err)
	}
	after, err := plugin.LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := after.Entry("other-install-only")
	if !ok {
		t.Fatalf("the foreign entry was dropped: %v", after.Names())
	}
	if !e.Disabled {
		t.Error("the foreign entry lost its disabled flag")
	}
}

// The regenerated list is sorted so two runs produce the same file, which is what makes it readable
// in a diff.
func TestTheRegeneratedManifestIsStable(t *testing.T) {
	s := NewAppService(nil)
	defer s.Close()
	dir := t.TempDir()
	s.rt.dataDir = dir

	if _, err := s.WritePluginManifest(); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(plugin.ManifestPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WritePluginManifest(); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(plugin.ManifestPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("two regenerations produced different files")
	}
	m, err := plugin.LoadManifest(plugin.ManifestPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	got := m.Names()
	if !sort.StringsAreSorted(got) && len(got) > 1 {
		t.Fatalf("names are not in a stable order: %v", got)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

// A plugin's settings reach it through the manifest, and the misspelling complaint reaches the log.
// This is the whole chain in one test: file on disk, read once, one plugin's entry handed to its
// builder, and the plugin able to say which keys it did not understand.
func TestPluginSettingsReachThePluginAndReportMisspellings(t *testing.T) {
	resetPluginSettingsCache()
	t.Cleanup(resetPluginSettingsCache)

	s := NewAppService(nil)
	defer s.Close()
	dir := t.TempDir()
	s.rt.dataDir = dir

	m := plugin.Manifest{Version: 1, Plugins: []plugin.ManifestEntry{
		{Name: "rekit", Settings: map[string]any{"re_home": "D:/cases", "typo_key": true}},
	}}
	if err := m.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	resetPluginSettingsCache()

	env := s.rekitEnv()
	if env.Settings == nil {
		t.Fatal("the plugin got no settings")
	}
	if got := env.Settings.String("re_home", ""); got != "D:/cases" {
		t.Fatalf("re_home = %q, want the manifest value", got)
	}
	// The plugin reads its two keys, so the third one is unknown and has to be named: a misspelled
	// key that nothing reports is the most common way a settings file silently does nothing.
	warn := env.Settings.Warn()
	if !strings.Contains(warn, "typo_key") {
		t.Fatalf("the misspelling was not reported: %q", warn)
	}
}

// The manifest is read once per process. A reload must not depend on the file's current contents in a
// way the status view cannot explain, so a second read returns what the process started with.
func TestTheManifestIsReadOncePerProcess(t *testing.T) {
	resetPluginSettingsCache()
	t.Cleanup(resetPluginSettingsCache)

	dir := t.TempDir()
	first := plugin.Manifest{Plugins: []plugin.ManifestEntry{{Name: "a"}}}
	if err := first.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	if got, err := loadPluginManifest(dir); err != nil || len(got.Plugins) != 1 {
		t.Fatalf("first read: %+v, %v", got, err)
	}
	second := plugin.Manifest{Plugins: []plugin.ManifestEntry{{Name: "a"}, {Name: "b"}}}
	if err := second.Save(plugin.ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	got, err := loadPluginManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Plugins) != 1 {
		t.Fatalf("the manifest was re-read mid-process: %+v", got.Plugins)
	}
}

// A plugin with no entry, an unreadable manifest and a plugin with no settings all read as "no
// settings", so every accessor takes its default instead of failing.
func TestPluginSettingsAreEmptyRatherThanFailing(t *testing.T) {
	resetPluginSettingsCache()
	t.Cleanup(resetPluginSettingsCache)

	s := NewAppService(nil)
	defer s.Close()
	s.rt.dataDir = t.TempDir()

	if got := s.pluginSettings("nothing-here"); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
	// A runtime with no data dir is the same case.
	s.rt.dataDir = ""
	if got := s.pluginSettings("x"); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
