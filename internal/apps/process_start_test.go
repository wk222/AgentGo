package apps

import (
	"path/filepath"
	"strings"
	"testing"
)

const startableApp = `{
  "schema_version": 1,
  "name": "sender",
  "description": "send things",
  "kind": "process",
  "base_url": "http://127.0.0.1:17999",
  "health": "/api/ping",
  "start": {"command": ["python", "server.py", "--quiet"], "cwd": "srv", "env": {"MODE": "demo"}, "ready_seconds": 7},
  "actions": [
    {"name": "send", "method": "POST", "path": "/api/send", "risk": "high", "mutating": true, "dry_run_param": "dry_run"},
    {"name": "lookup", "method": "POST", "path": "/api/lookup", "read_only": true},
    {"name": "status", "method": "GET", "path": "/api/status"},
    {"name": "poke", "path": "/api/poke"}
  ]
}`

func discoveredStartable(t *testing.T, body string) (InnerApp, string) {
	t.Helper()
	dir := writeApp(t, body)
	found := DiscoverApps([]string{dir})
	if len(found.Problems) != 0 || len(found.Apps) != 1 {
		t.Fatalf("problems=%v apps=%v", found.Problems, found.Apps)
	}
	return found.Apps[0].ToInnerApp(), dir
}

// Every attribute ToInnerApp writes has to be one processConfigOf knows to skip. A new attribute that is
// missing from the list is read back as an action called "<name>.<attr>", whose value ("true") is not a
// path, and the whole app fails to load - which is exactly what happened to .mutating once.
func TestEveryActionAttributeSurvivesTheMetadataRoundTrip(t *testing.T) {
	app, _ := discoveredStartable(t, startableApp)
	cfg, _, err := processConfigOf(app)
	if err != nil {
		t.Fatalf("an app that declares read_only must still load: %v", err)
	}
	if len(cfg.Actions) != 4 {
		names := []string{}
		for n := range cfg.Actions {
			names = append(names, n)
		}
		t.Fatalf("actions = %v, want exactly send, lookup, status and poke", names)
	}
	for name := range cfg.Actions {
		if strings.Contains(name, ".") {
			t.Errorf("attribute leaked as an action: %q", name)
		}
	}
}

func TestTheDeclaredConsequencesReachThePolicy(t *testing.T) {
	app, _ := discoveredStartable(t, startableApp)
	cases := []struct {
		action   string
		mutating bool
		risk     string
	}{
		{"send", true, "high"},
		// A POST that only reads says so; otherwise it would be asked about like a write.
		{"lookup", false, "low"},
		{"status", false, "low"},
		// A POST that says nothing is assumed to change something: a declaration may only err towards asking.
		{"poke", true, "medium"},
	}
	for _, c := range cases {
		p, ok := ProcessActionPolicyOf(app, c.action)
		if !ok {
			t.Fatalf("%s: no policy", c.action)
		}
		if p.Mutating != c.mutating || p.Risk != c.risk {
			t.Errorf("%s: mutating=%v risk=%q, want %v %q", c.action, p.Mutating, p.Risk, c.mutating, c.risk)
		}
	}
	if p, _ := ProcessActionPolicyOf(app, "send"); p.DryRunParam != "dry_run" {
		t.Errorf("dry_run_param = %q", p.DryRunParam)
	}
	// info and discover are built in and only read: they are not declared, so there is nothing to ask about.
	if _, ok := ProcessActionPolicyOf(app, "info"); ok {
		t.Error("the built-in info action must not report a policy")
	}
	if _, ok := ProcessActionPolicyOf(InnerApp{Name: "wf", Kind: "workflow"}, "send"); ok {
		t.Error("a non-process app has no process policy")
	}
}

// A declaration that calls a write "low" is wrong, and the approval layer must not inherit the mistake
// even if the declaration never went through Validate.
func TestALowRiskWriteIsRaisedNotTrusted(t *testing.T) {
	a := ProcessAction{Method: "POST", Mutating: true, Risk: "low"}
	if a.EffectiveRisk() != "medium" {
		t.Errorf("risk = %q, want medium", a.EffectiveRisk())
	}
	if (ProcessAction{Method: "GET", Risk: "nonsense"}).EffectiveRisk() != "low" {
		t.Error("an unrecognised risk on a read is low")
	}
	if (ProcessAction{Method: "DELETE"}).EffectiveRisk() != "medium" {
		t.Error("an undeclared DELETE is a change")
	}
}

func TestTheStartBlockIsReadBackWithItsFolderResolved(t *testing.T) {
	app, dir := discoveredStartable(t, startableApp)
	start, ok := ProcessStartOf(app)
	if !ok {
		t.Fatal("no start block")
	}
	if got := start.CommandLine(); got != "python server.py --quiet" {
		t.Errorf("command line = %q", got)
	}
	if want := filepath.Join(dir, "srv"); start.Dir != want {
		t.Errorf("dir = %q, want %q", start.Dir, want)
	}
	if start.Env["MODE"] != "demo" || start.ReadySeconds != 7 {
		t.Errorf("env=%v ready=%d", start.Env, start.ReadySeconds)
	}
	if names := start.EnvNames(); len(names) != 1 || names[0] != "MODE" {
		t.Errorf("env names = %v", names)
	}
}

func TestAnAppWithoutAStartBlockIsNotStartable(t *testing.T) {
	app, _ := discoveredStartable(t, validProcessApp)
	if _, ok := ProcessStartOf(app); ok {
		t.Error("no start block declared, so this runtime has no way to start it")
	}
}

func TestADisplayedCommandMakesArgumentsWithSpacesUnambiguous(t *testing.T) {
	got := ProcessStart{Command: []string{"python", "my server.py", ""}}.CommandLine()
	if got != `python "my server.py" ""` {
		t.Errorf("command line = %q", got)
	}
}

// Starting a program runs what is on disk, so a start block that could run something other than what it
// looks like it runs is refused when it is loaded, not when it is approved.
func TestAStartBlockThatCouldRunSomethingElseIsRefused(t *testing.T) {
	cases := map[string]string{
		"no command":         `"start": {"command": []}`,
		"blank program":      `"start": {"command": [" "]}`,
		"shell line":         `"start": {"command": ["python server.py && del x"]}`,
		"absolute cwd":       `"start": {"command": ["python"], "cwd": "C:\\Windows"}`,
		"escaping cwd":       `"start": {"command": ["python"], "cwd": "../elsewhere"}`,
		"PATH override":      `"start": {"command": ["python"], "env": {"PATH": "C:\\evil"}}`,
		"PYTHONPATH":         `"start": {"command": ["python"], "env": {"PYTHONPATH": "x"}}`,
		"preload":            `"start": {"command": ["python"], "env": {"LD_PRELOAD": "x"}}`,
		"bad env name":       `"start": {"command": ["python"], "env": {"A=B": "x"}}`,
		"absurd ready delay": `"start": {"command": ["python"], "ready_seconds": 99999}`,
	}
	for name, start := range cases {
		body := `{"schema_version":1,"name":"x","kind":"process","base_url":"http://127.0.0.1:1",` + start + `}`
		found := DiscoverApps([]string{writeApp(t, body)})
		if len(found.Apps) != 0 || len(found.Problems) != 1 {
			t.Errorf("%s: apps=%d problems=%v, want it refused", name, len(found.Apps), found.Problems)
		}
	}
}

func TestAnActionCannotBeBothMutatingAndReadOnly(t *testing.T) {
	body := `{"schema_version":1,"name":"x","kind":"process","base_url":"http://127.0.0.1:1",
	  "actions":[{"name":"a","path":"/a","mutating":true,"read_only":true,"risk":"high"}]}`
	found := DiscoverApps([]string{writeApp(t, body)})
	if len(found.Apps) != 0 || len(found.Problems) != 1 {
		t.Fatalf("apps=%d problems=%v", len(found.Apps), found.Problems)
	}
	body = `{"schema_version":1,"name":"x","kind":"process","base_url":"http://127.0.0.1:1",
	  "actions":[{"name":"a","path":"/a","risk":"catastrophic"}]}`
	found = DiscoverApps([]string{writeApp(t, body)})
	if len(found.Apps) != 0 {
		t.Fatalf("an unknown risk word must be refused, got %d apps", len(found.Apps))
	}
}
