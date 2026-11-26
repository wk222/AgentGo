package apps

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func pingOf(t *testing.T, base string) map[string]any {
	t.Helper()
	resp, err := http.Get(base + "/api/ping")
	if err != nil {
		t.Fatalf("ping %s: %v", base, err)
	}
	defer resp.Body.Close()
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("ping %s: %v", base, err)
	}
	return got
}

// The collision seen live, with nothing mocked: two runtimes (two conversations, each with its own store) each
// scaffolded an app and each probed the port, found it free, and declared it. The second one started by adopting
// the first one's program, and every call it made went to the wrong app until the agent worked out why, by hand.
// Now the second app notices whose program holds the port, moves to a free one, and says so.
func TestTwoRuntimesThatPickedTheSamePortDoNotShareIt(t *testing.T) {
	havePython(t)
	ctx := context.Background()
	svcA, _, _ := newService(t)
	svcB, _, _ := newService(t)
	port, err := strconv.Atoi(freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	scaffold := func(svc *ProcessAppService, name string) ProcessScaffoldOutput {
		req := sampleScaffold("")
		out, err := svc.Scaffold(ctx, ProcessScaffoldInput{Name: name, Description: req.Description, Actions: req.Actions, Port: port})
		if err != nil {
			t.Fatalf("scaffold %s: %v", name, err)
		}
		if !strings.HasSuffix(out.BaseURL, ":"+strconv.Itoa(port)) {
			t.Fatalf("%s was declared at %s, the test needs both on port %d", name, out.BaseURL, port)
		}
		return out
	}
	a := scaffold(svcA, "alpha-app")
	b := scaffold(svcB, "beta-app")

	startA, err := svcA.Start(ctx, "alpha-app", false)
	if err != nil || startA.State != "started" {
		t.Fatalf("alpha: %+v err=%v", startA, err)
	}
	startB, err := svcB.Start(ctx, "beta-app", false)
	if err != nil {
		t.Fatalf("beta: %v", err)
	}

	if startB.State != "started" || startB.URL == startA.URL {
		t.Fatalf("beta should have started on a port of its own: alpha=%+v beta=%+v", startA, startB)
	}
	if !strings.Contains(startB.Note, "alpha-app") || !strings.Contains(startB.Note, strconv.Itoa(port)) {
		t.Errorf("the note should say which app held which port: %q", startB.Note)
	}
	// Each answers as itself, from its own folder.
	for _, who := range []struct {
		url, name, dir string
	}{{startA.URL, "alpha-app", a.Dir}, {startB.URL, "beta-app", b.Dir}} {
		got := pingOf(t, who.url)
		dir, _ := got["dir"].(string)
		if got["app"] != who.name || dir == "" || !sameFolder(dir, who.dir) {
			t.Errorf("%s answers %v, want its own name and folder %s", who.url, got, who.dir)
		}
	}
	// The port was written where the runtime reads it from, and only there.
	decl, err := LoadAppDeclaration(filepath.Join(b.Dir, AppManifestFileName))
	if err != nil || decl.BaseURL != startB.URL {
		t.Fatalf("declaration base_url = %q (err %v), want %q", decl.BaseURL, err, startB.URL)
	}
	rep, err := svcB.Verify(ctx, "beta-app")
	if err != nil || !rep.OK {
		t.Fatalf("beta must verify at its new address: %+v err=%v", rep.VerifyReport, err)
	}
	// And once moved it stays put: starting again finds its own program running.
	again, err := svcB.Start(ctx, "beta-app", false)
	if err != nil || again.State != "already_running" || again.URL != startB.URL || again.Note != "" {
		t.Errorf("a second start: %+v err=%v", again, err)
	}
}

const sampleDeclaration = `{
  "schema_version": 1,
  "name": "todo-inbox",
  "kind": "process",
  "base_url": "http://127.0.0.1:17900",
  "health": "/api/ping",
  "actions": [
    {"name": "add_task", "method": "POST", "path": "/api/add_task"}
  ]
}
`

func TestRewriteBaseURLChangesNothingElse(t *testing.T) {
	path := filepath.Join(t.TempDir(), AppManifestFileName)
	if err := os.WriteFile(path, []byte(sampleDeclaration), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := rewriteBaseURL(path, "http://127.0.0.1:17955"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	want := strings.Replace(sampleDeclaration, "17900", "17955", 1)
	if string(got) != want {
		t.Fatalf("the file should differ in the port only:\n%s", got)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Error("the temporary file was left behind")
	}
}

func TestRewriteBaseURLLeavesAFileItCannotBeSureAboutAlone(t *testing.T) {
	for name, text := range map[string]string{
		"no base_url":  `{"name": "x"}`,
		"two base_url": `{"base_url": "http://127.0.0.1:1", "other": {"base_url": "http://127.0.0.1:2"}}`,
	} {
		path := filepath.Join(t.TempDir(), AppManifestFileName)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := rewriteBaseURL(path, "http://127.0.0.1:17955"); err == nil || !strings.Contains(err.Error(), "by hand") {
			t.Errorf("%s: err = %v, want a refusal that says to change it by hand", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("%s: the file was changed: %s", name, got)
		}
	}
}

func TestWithPortKeepsTheHost(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:17900":  "http://127.0.0.1:17950",
		"http://localhost:17900/": "http://localhost:17950",
	} {
		if got, err := withPort(in, 17950); err != nil || got != want {
			t.Errorf("withPort(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestAnAppWithNoDeclarationFileCannotBeMovedAndSaysWhy(t *testing.T) {
	svc, _, _ := newService(t)
	_, _, err := svc.moveOffTakenPort(context.Background(), InnerApp{Name: "loose"}, "http://127.0.0.1:17900", "the app todo-inbox")
	if err == nil || !strings.Contains(err.Error(), "todo-inbox") || !strings.Contains(err.Error(), AppManifestFileName) {
		t.Fatalf("err = %v, want it to name who holds the port and what is missing", err)
	}
}
