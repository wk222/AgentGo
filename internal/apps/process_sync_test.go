package apps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scaffoldedService(t *testing.T) (*ProcessAppService, ProcessScaffoldOutput) {
	t.Helper()
	havePython(t)
	svc, _, _ := newService(t)
	out, err := svc.Scaffold(context.Background(), scaffoldInput())
	if err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	return svc, out
}

func editServer(t *testing.T, dir string, edit func(string) string) {
	t.Helper()
	path := filepath.Join(dir, "server.py")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(edit(string(raw))), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The agent changes an action in server.py and starts the app. It does not have to find a shell that runs Python,
// run --sync-declaration, and come back: starting makes the declaration say what the code says.
func TestStartRegeneratesTheDeclarationFromTheHandlers(t *testing.T) {
	svc, out := scaffoldedService(t)
	ctx := context.Background()
	editServer(t, out.Dir, func(s string) string {
		if strings.Count(s, `@app.action("targets"`) != 1 {
			t.Fatalf("the scaffold no longer has the action this test renames:\n%s", s)
		}
		return strings.Replace(s, `@app.action("targets"`, `@app.action("list_targets"`, 1)
	})

	res, err := svc.Start(ctx, "report-sender", false)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if res.State != "started" {
		t.Fatalf("state = %s", res.State)
	}
	if !strings.Contains(res.Note, "list_targets") || !strings.Contains(res.Note, "regenerated") {
		t.Errorf("the note should say the declaration was regenerated and what it now lists: %q", res.Note)
	}
	if got := strings.Join(res.Actions, ","); got != "send,list_targets" {
		t.Errorf("actions = %s, want the renamed one", got)
	}
	decl, err := LoadAppDeclaration(filepath.Join(out.Dir, AppManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range decl.Actions {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "send,list_targets" || decl.BaseURL != out.BaseURL {
		t.Errorf("declaration actions=%v base_url=%s, want the renamed action and the same address", names, decl.BaseURL)
	}
	rep, err := svc.Verify(ctx, "report-sender")
	if err != nil || !rep.OK {
		t.Fatalf("the app must verify without anybody having run the sync: %+v err=%v", rep.VerifyReport, err)
	}
}

// Nothing to regenerate is nothing to say.
func TestAnUnchangedDeclarationSaysNothing(t *testing.T) {
	svc, _ := scaffoldedService(t)
	res, err := svc.Start(context.Background(), "report-sender", false)
	if err != nil || res.State != "started" {
		t.Fatalf("start: %+v err=%v", res, err)
	}
	if res.Note != "" {
		t.Errorf("a fresh scaffold needed no regeneration, but: %q", res.Note)
	}
}

// A server.py that does not even load cannot start, and the reason is on the screen at once, not after a wait
// for a port nobody listens on.
func TestAServerThatDoesNotLoadIsReportedBeforeAnythingIsStarted(t *testing.T) {
	svc, out := scaffoldedService(t)
	editServer(t, out.Dir, func(s string) string { return s + "\ndef broken(:\n    pass\n" })

	_, err := svc.Start(context.Background(), "report-sender", false)
	if err == nil || !strings.Contains(err.Error(), "does not load") || !strings.Contains(err.Error(), "SyntaxError") {
		t.Fatalf("err = %v, want it to say server.py does not load and show Python's complaint", err)
	}
	if svc.Supervisor.Status("report-sender").Running {
		t.Error("a program that cannot load was started")
	}
}

// A program that is running keeps the declaration it was started with: the code on disk is not what runs, so
// regenerating from it would describe a program that is not there. Only a start looks at the code.
func TestARunningAppIsNotSyncedAgainUntilItIsRestarted(t *testing.T) {
	svc, out := scaffoldedService(t)
	ctx := context.Background()
	if res, err := svc.Start(ctx, "report-sender", false); err != nil || res.State != "started" {
		t.Fatalf("start: %+v err=%v", res, err)
	}
	editServer(t, out.Dir, func(s string) string { return s + "\ndef broken(:\n    pass\n" })

	again, err := svc.Start(ctx, "report-sender", false)
	if err != nil || again.State != "already_running" {
		t.Fatalf("a running app asked to start again: %+v err=%v", again, err)
	}
	if _, err := svc.Start(ctx, "report-sender", true); err == nil || !strings.Contains(err.Error(), "does not load") {
		t.Errorf("a restart looks at the code on disk, which does not load: err = %v", err)
	}
}

// Only an app built on the kit answers --sync-declaration. Anything else would start serving, so it is never
// asked.
func TestAnAppNotBuiltOnTheKitIsNeverAskedToSync(t *testing.T) {
	havePython(t)
	svc, _, _ := newService(t)
	ctx := context.Background()
	for name, setup := range map[string]struct {
		withKit bool
		script  string
	}{
		"a hand-made server.py without the kit": {false, "server.py"},
		"the kit, but another script":           {true, "main.py"},
	} {
		dir := t.TempDir()
		source := filepath.Join(dir, AppManifestFileName)
		for file, text := range map[string]string{
			setup.script:        "import sys\nopen('ran.txt', 'w').write(' '.join(sys.argv))\n",
			AppManifestFileName: "{}",
		} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if setup.withKit {
			if err := os.WriteFile(filepath.Join(dir, "aap_kit.py"), []byte("# kit\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		app := InnerApp{Name: "hand-made", Metadata: map[string]string{"app.source": source}}
		note, err := svc.syncDeclaration(ctx, app, ProcessStart{Command: []string{"python", setup.script}, Dir: dir})
		if note != "" || err != nil {
			t.Errorf("%s: note=%q err=%v", name, note, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ran.txt")); err == nil {
			t.Errorf("%s: the script was run, and it would have started serving", name)
		}
	}
}

// If the script does not return, the sync is ended with everything it started, and the agent is told why.
func TestASyncThatNeverEndsIsEndedAndSaysSo(t *testing.T) {
	havePython(t)
	svc, _, _ := newService(t)
	svc.SyncTimeout = time.Second
	dir := t.TempDir()
	for file, text := range map[string]string{
		"server.py":         "import time\nprint('serving...', flush=True)\ntime.sleep(60)\n",
		"aap_kit.py":        "# kit\n",
		AppManifestFileName: "{}",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := InnerApp{Name: "slow", Metadata: map[string]string{"app.source": filepath.Join(dir, AppManifestFileName)}}

	began := time.Now()
	_, err := svc.syncDeclaration(context.Background(), app, ProcessStart{Command: []string{"python", "server.py"}, Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "did not finish within") || !strings.Contains(err.Error(), "serving...") {
		t.Fatalf("err = %v, want the limit and what the script printed", err)
	}
	if took := time.Since(began); took > 15*time.Second {
		t.Errorf("took %s, the limit was one second", took)
	}
}

func TestTailTextCutsAtALineStart(t *testing.T) {
	if got := tailText("", 10); got != "(no output)" {
		t.Errorf("empty = %q", got)
	}
	got := tailText("first line\nsecond line\nthird line\n", 20)
	if got != "third line" && got != "second line\nthird line" {
		t.Errorf("tail = %q", got)
	}
	if strings.HasPrefix(got, "ond") || strings.HasPrefix(got, "d line") {
		t.Errorf("handed half a line: %q", got)
	}
}
