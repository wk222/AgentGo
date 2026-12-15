package apps

import (
	"os"
	"path/filepath"
	"testing"
)

// writeApp drops an agentgo-app.json into a temp directory and returns the directory.
func writeApp(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, AppManifestFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const validProcessApp = `{
  "schema_version": 1,
  "name": "wechat-report",
  "description": "Send reports to WeChat groups.",
  "kind": "process",
  "base_url": "http://127.0.0.1:17890",
  "discover": "/api/dispatch/targets",
  "actions": [
    {"name": "dispatch", "method": "POST", "path": "/api/dispatch", "wait_param": "wait", "default_wait": 300, "risk": "high", "mutating": true},
    {"name": "status", "path": "/api/dispatch/status", "risk": "low"}
  ]
}`

// A program describes itself in its own directory, and the scan turns that into an app record. This is
// the whole point: connecting a program does not require editing this runtime.
func TestADeclarationBecomesAnAppRecord(t *testing.T) {
	dir := writeApp(t, validProcessApp)
	found := DiscoverApps([]string{dir})
	if len(found.Problems) != 0 {
		t.Fatalf("problems = %v", found.Problems)
	}
	if len(found.Apps) != 1 {
		t.Fatalf("apps = %v", found.Apps)
	}
	app := found.Apps[0].ToInnerApp()
	if app.Name != "wechat-report" || app.Kind != "process" {
		t.Fatalf("app = %+v", app)
	}
	if !app.Enabled {
		t.Error("a declaration is an explicit act and should be enabled by default")
	}
	// The metadata is what the process invoker reads, so it has to carry the endpoint and the actions.
	if app.Metadata[processBaseURLKey] != "http://127.0.0.1:17890" {
		t.Errorf("base url metadata = %q", app.Metadata[processBaseURLKey])
	}
	if got := app.Metadata["process.action.dispatch"]; got != "POST /api/dispatch?wait=300" {
		t.Errorf("dispatch metadata = %q", got)
	}
	if got := app.Metadata["process.action.dispatch.risk"]; got != "high" {
		t.Errorf("dispatch risk metadata = %q", got)
	}
	if len(app.Exports) != 2 {
		t.Errorf("exports = %v, want the two action names", app.Exports)
	}
}

// The manifest a model reads must list the app's actions, or the model has to guess which capability
// names exist. This is the path that connects the declaration to what the model sees.
func TestTheManifestListsProcessActions(t *testing.T) {
	dir := writeApp(t, validProcessApp)
	found := DiscoverApps([]string{dir})
	if len(found.Apps) != 1 {
		t.Fatalf("apps = %v", found.Apps)
	}
	m := ManifestFor(found.Apps[0].ToInnerApp())
	names := map[string]bool{}
	for _, a := range m.Actions {
		names[a.Name] = true
	}
	for _, want := range []string{"info", "discover", "dispatch", "status"} {
		if !names[want] {
			t.Errorf("manifest is missing %q: %v", want, m.Actions)
		}
	}
}

// A mutating action claiming low risk would be approved silently by a policy that trusts the
// declaration. This is the rule that must never be relaxed, for the same reason it exists on declared
// tools.
func TestAMutatingActionCannotClaimLowRisk(t *testing.T) {
	body := `{
	  "name": "bad", "kind": "process", "base_url": "http://127.0.0.1:1",
	  "actions": [{"name": "send", "path": "/send", "risk": "low", "mutating": true}]
	}`
	dir := writeApp(t, body)
	found := DiscoverApps([]string{dir})
	if len(found.Apps) != 0 {
		t.Fatal("a mutating low-risk action was accepted")
	}
	if len(found.Problems) == 0 {
		t.Fatal("the rejection was not reported")
	}
}

// A declaration that cannot be called is refused at load rather than offered and then failing every
// time.
func TestABadDeclarationIsRejected(t *testing.T) {
	cases := map[string]string{
		"no base url":       `{"name":"x","kind":"process"}`,
		"relative base url": `{"name":"x","kind":"process","base_url":"localhost:8080"}`,
		"action without /":  `{"name":"x","kind":"process","base_url":"http://a","actions":[{"name":"a","path":"send"}]}`,
		"duplicate action":  `{"name":"x","kind":"process","base_url":"http://a","actions":[{"name":"a","path":"/a"},{"name":"a","path":"/b"}]}`,
		"ui kind in a file": `{"name":"x","kind":"ui"}`,
		"no name":           `{"kind":"process","base_url":"http://a"}`,
		"bad http method":   `{"name":"x","kind":"process","base_url":"http://a","actions":[{"name":"a","path":"/a","method":"TRACE"}]}`,
	}
	for label, body := range cases {
		dir := writeApp(t, body)
		found := DiscoverApps([]string{dir})
		if len(found.Apps) != 0 {
			t.Errorf("%s: accepted", label)
		}
		if len(found.Problems) == 0 {
			t.Errorf("%s: rejected with no reported reason", label)
		}
	}
}

// Two declarations for one name would make "which app is this" ambiguous and the audit unable to tell
// them apart.
func TestTwoDeclarationsCannotShareAName(t *testing.T) {
	root := t.TempDir()
	for _, sub := range []string{"one", "two"} {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, AppManifestFileName), []byte(validProcessApp), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := DiscoverApps([]string{root})
	if len(found.Apps) != 1 {
		t.Fatalf("apps = %v, want one", found.Apps)
	}
	if len(found.Problems) == 0 {
		t.Fatal("the duplicate was not reported")
	}
}

// The scan is one level deep on purpose: a declaration lives beside the program, and recursing would find
// the same app through a build directory and its source, producing two entries for one capability.
func TestTheScanIsOneLevelDeep(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, AppManifestFileName), []byte(validProcessApp), 0o644); err != nil {
		t.Fatal(err)
	}
	if found := DiscoverApps([]string{root}); len(found.Apps) != 0 {
		t.Fatalf("a deeply nested declaration was found: %v", found.Apps)
	}
	// A declaration directly in a subdirectory is found.
	shallow := filepath.Join(root, "app")
	if err := os.MkdirAll(shallow, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shallow, AppManifestFileName), []byte(validProcessApp), 0o644); err != nil {
		t.Fatal(err)
	}
	if found := DiscoverApps([]string{root}); len(found.Apps) != 1 {
		t.Fatalf("a declaration one level down was not found: %v", found.Problems)
	}
}

// A directory that does not exist is normal: the scan list is broad and most of it will be absent.
func TestAMissingDirectoryIsNotAProblem(t *testing.T) {
	found := DiscoverApps([]string{filepath.Join(t.TempDir(), "does-not-exist"), ""})
	if len(found.Apps) != 0 || len(found.Problems) != 0 {
		t.Fatalf("apps=%v problems=%v", found.Apps, found.Problems)
	}
}

// A disabled declaration is still discovered, so the app shows up in a list with a reason instead of
// vanishing.
func TestADisabledDeclarationIsStillDiscovered(t *testing.T) {
	body := `{
	  "name": "off", "kind": "process", "base_url": "http://127.0.0.1:1", "enabled": false,
	  "actions": [{"name": "a", "path": "/a"}]
	}`
	dir := writeApp(t, body)
	found := DiscoverApps([]string{dir})
	if len(found.Apps) != 1 {
		t.Fatalf("a disabled declaration was not discovered: %v", found.Problems)
	}
	if found.Apps[0].ToInnerApp().Enabled {
		t.Error("the record should be disabled")
	}
}
