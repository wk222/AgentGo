package apps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/pathgrant"
)

func newService(t *testing.T) (*ProcessAppService, *Store, string) {
	t.Helper()
	store := testAppStore(t)
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	ws := t.TempDir()
	return &ProcessAppService{Store: store, Supervisor: sup, Workspace: func() string { return ws }, DataDir: t.TempDir()}, store, ws
}

func writeDeclaration(t *testing.T, dir string, d AppDeclaration) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, AppManifestFileName)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func scaffoldInput() ProcessScaffoldInput {
	req := sampleScaffold("")
	return ProcessScaffoldInput{Name: req.Name, Description: req.Description, Actions: req.Actions}
}

func TestScaffoldRegistersTheAppAndSaysWhatToDoNext(t *testing.T) {
	svc, store, ws := newService(t)
	var announced []string
	svc.OnRegistered = func(a InnerApp) { announced = append(announced, a.Name) }

	out, err := svc.Scaffold(context.Background(), scaffoldInput())
	if err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	if want := filepath.Join(ws, ".agentgo", "apps", "report-sender"); out.Dir != want {
		t.Errorf("dir = %s, want %s", out.Dir, want)
	}
	app, err := store.GetByName(context.Background(), "report-sender")
	if err != nil || app.Kind != "process" || !app.Enabled {
		t.Fatalf("stored app = %+v err=%v", app, err)
	}
	if got := strings.Join(app.Exports, ","); got != "send,targets" {
		t.Errorf("exports = %s", got)
	}
	if len(announced) != 1 || announced[0] != "report-sender" {
		t.Errorf("OnRegistered saw %v", announced)
	}
	steps := strings.Join(out.NextSteps, "\n")
	for _, want := range []string{"handle_send", "handle_targets", "ctx.dry_run", "start_process_app", "verify_process_app", "--sync-declaration", "a new id"} {
		if !strings.Contains(steps, want) {
			t.Errorf("next steps lack %q:\n%s", want, steps)
		}
	}
	if !out.Registered || len(out.Files) == 0 || out.BaseURL == "" {
		t.Errorf("output = %+v", out)
	}
}

func TestScaffoldWillNotReplaceAnAppOfAnotherKind(t *testing.T) {
	svc, store, ws := newService(t)
	ctx := context.Background()
	if err := store.Upsert(ctx, InnerApp{Name: "report-sender", Kind: "workflow", Description: "mine", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, overwrite := range []bool{false, true} {
		in := scaffoldInput()
		in.Overwrite = overwrite
		_, err := svc.Scaffold(ctx, in)
		if err == nil || !strings.Contains(err.Error(), "workflow") {
			t.Fatalf("overwrite=%v: err = %v, want a refusal that names the other kind", overwrite, err)
		}
	}
	got, _ := store.GetByName(ctx, "report-sender")
	if got.Kind != "workflow" || got.Description != "mine" {
		t.Errorf("the existing app was changed: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(ws, ".agentgo", "apps", "report-sender")); err == nil {
		t.Error("a refused scaffold must not leave a folder behind")
	}
}

func TestScaffoldKeepsAnExistingProcessAppUnlessAskedToReplaceIt(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	if _, err := svc.Scaffold(ctx, scaffoldInput()); err != nil {
		t.Fatal(err)
	}
	first, _ := store.GetByName(ctx, "report-sender")

	if _, err := svc.Scaffold(ctx, scaffoldInput()); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("a second scaffold of the same name: err = %v", err)
	}
	in := scaffoldInput()
	in.Overwrite = true
	if _, err := svc.Scaffold(ctx, in); err != nil {
		t.Fatalf("with overwrite: %v", err)
	}
	again, _ := store.GetByName(ctx, "report-sender")
	if again.ID != first.ID || again.CreatedAt != first.CreatedAt {
		t.Errorf("replacing must keep the identity: %s/%d -> %s/%d", first.ID, first.CreatedAt, again.ID, again.CreatedAt)
	}
}

func TestTwoScaffoldsDoNotShareAPort(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	a, err := svc.Scaffold(ctx, scaffoldInput())
	if err != nil {
		t.Fatal(err)
	}
	in := scaffoldInput()
	in.Name = "second-sender"
	b, err := svc.Scaffold(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if a.BaseURL == b.BaseURL {
		t.Errorf("both apps were given %s", a.BaseURL)
	}
}

// The folders the runtime keeps closed (its own data, credentials, the system) are closed to what the agent
// creates here as well. The test closes a folder of its own: pointing a sabotaged build at the real system
// folder would write into it.
func TestFoldersTheRuntimeKeepsClosedAreRefused(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	closed := t.TempDir()
	pathgrant.Default.Protect(closed)

	in := scaffoldInput()
	in.Dir = filepath.Join(closed, "report-sender")
	if _, err := svc.Scaffold(ctx, in); err == nil {
		t.Errorf("a scaffold into %s must be refused", in.Dir)
	}
	if _, err := os.Stat(in.Dir); err == nil {
		t.Errorf("%s was created", in.Dir)
	}

	other := filepath.Join(closed, "declared")
	writeDeclaration(t, other, AppDeclaration{Name: "declared", Kind: "process", BaseURL: "http://127.0.0.1:17997"})
	if _, err := svc.Register(ctx, other); err == nil {
		t.Errorf("a declaration inside %s must not be read", closed)
	}
}

func TestRegisterReadsAFolderAndRunsNothing(t *testing.T) {
	svc, _, _ := newService(t)
	elsewhere := t.TempDir()
	res, err := ScaffoldProcessApp(sampleScaffold(filepath.Join(elsewhere, "report-sender")))
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.Register(context.Background(), res.Dir)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if out.Name != "report-sender" || !out.Startable || strings.Join(out.Actions, ",") != "send,targets" {
		t.Errorf("output = %+v", out)
	}
	if !strings.Contains(out.Note, "Nothing was started") {
		t.Errorf("note = %q", out.Note)
	}
	if st := svc.Supervisor.Status("report-sender"); st.Running || st.PID != 0 {
		t.Errorf("registering started something: %+v", st)
	}
	// the file itself works as well as its folder
	if _, err := svc.Register(context.Background(), res.Declaration); err != nil {
		t.Errorf("register by file: %v", err)
	}
}

func TestRegisterRefusesWhatIsInvalidOrWouldReplaceAnotherApp(t *testing.T) {
	svc, store, ws := newService(t)
	ctx := context.Background()

	bad := filepath.Join(ws, "bad")
	writeDeclaration(t, bad, AppDeclaration{Name: "bad-app", Kind: "process"}) // no base_url
	if _, err := svc.Register(ctx, bad); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Errorf("an invalid declaration: err = %v", err)
	}
	if _, err := svc.Register(ctx, filepath.Join(ws, "nowhere")); err == nil {
		t.Error("a folder without a declaration must be refused")
	}

	if err := store.Upsert(ctx, InnerApp{Name: "taken", Kind: "ui", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	clash := filepath.Join(ws, "clash")
	writeDeclaration(t, clash, AppDeclaration{Name: "taken", Kind: "process", BaseURL: "http://127.0.0.1:17999"})
	if _, err := svc.Register(ctx, clash); err == nil || !strings.Contains(err.Error(), "ui") {
		t.Errorf("a name held by a ui app: err = %v", err)
	}
	if got, _ := store.GetByName(ctx, "taken"); got.Kind != "ui" {
		t.Errorf("the ui app was replaced: %+v", got)
	}
}

func TestAnEditToTheDeclarationTakesEffectWithoutARescan(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	out, err := svc.Scaffold(ctx, scaffoldInput())
	if err != nil {
		t.Fatal(err)
	}

	// the agent adds an action to the declaration
	decl, err := LoadAppDeclaration(filepath.Join(out.Dir, AppManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	decl.Actions = append(decl.Actions, AppActionDeclaration{Name: "history", Method: "GET", Path: "/api/history"})
	writeDeclaration(t, out.Dir, decl)

	fresh, err := svc.refreshed(ctx, "report-sender")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if !contains(fresh.Exports, "history") {
		t.Errorf("exports after the edit = %v", fresh.Exports)
	}
	if stored, _ := store.GetByName(ctx, "report-sender"); !contains(stored.Exports, "history") {
		t.Errorf("the store still holds the old declaration: %v", stored.Exports)
	}

	// an edit that breaks the file changes nothing and says why
	if err := os.WriteFile(filepath.Join(out.Dir, AppManifestFileName), []byte(`{"name": "report-sender", "kind": "process"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.refreshed(ctx, "report-sender"); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Errorf("a broken edit: err = %v", err)
	}
	if stored, _ := store.GetByName(ctx, "report-sender"); !contains(stored.Exports, "history") || !contains(stored.Exports, "send") {
		t.Errorf("a broken edit changed the stored app: %v", stored.Exports)
	}
}

func TestRefreshingDoesNotSwitchBackOnAnAppSomeoneSwitchedOff(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	if _, err := svc.Scaffold(ctx, scaffoldInput()); err != nil {
		t.Fatal(err)
	}
	app, _ := store.GetByName(ctx, "report-sender")
	app.Enabled = false
	if err := store.Upsert(ctx, app); err != nil {
		t.Fatal(err)
	}
	fresh, err := svc.refreshed(ctx, "report-sender")
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Enabled {
		t.Error("a refresh re-enabled an app that was switched off")
	}
	if stored, _ := store.GetByName(ctx, "report-sender"); stored.Enabled {
		t.Error("the store holds it enabled again")
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestOnlyProcessAppsAreWorkedOnAndTheErrorListsThem(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	if err := store.Upsert(ctx, InnerApp{Name: "a-workflow", Kind: "workflow", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scaffold(ctx, scaffoldInput()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(ctx, "a-workflow", false); err == nil || !strings.Contains(err.Error(), "workflow") {
		t.Errorf("starting a workflow app: err = %v", err)
	}
	_, err := svc.Start(ctx, "no-such-app", false)
	if err == nil || !strings.Contains(err.Error(), "report-sender") {
		t.Errorf("an unknown name must list the process apps that exist: %v", err)
	}
	if _, err := svc.Verify(ctx, "a-workflow"); err == nil {
		t.Error("verifying a workflow app must be refused")
	}
}

func TestStartExplainsWhatToAddWhenThereIsNoCommand(t *testing.T) {
	svc, _, ws := newService(t)
	ctx := context.Background()
	dir := filepath.Join(ws, "manual")
	writeDeclaration(t, dir, AppDeclaration{Name: "manual", Kind: "process", BaseURL: "http://127.0.0.1:17998"})
	if _, err := svc.Register(ctx, dir); err != nil {
		t.Fatal(err)
	}
	out, err := svc.Register(ctx, dir)
	if err != nil || out.Startable || !strings.Contains(out.Note, "no start command") {
		t.Errorf("register output = %+v err=%v", out, err)
	}
	if _, err := svc.Start(ctx, "manual", false); err == nil || !strings.Contains(err.Error(), "start") || !strings.Contains(err.Error(), "command") {
		t.Errorf("start: err = %v", err)
	}
}

// A program that is already answering but was not started here is not the code that was just edited.
// A restart that quietly carries on with it would leave the agent debugging a program it did not change.
func TestRestartNeverAdoptsAProgramItDidNotStart(t *testing.T) {
	svc, _, ws := newService(t)
	ctx := context.Background()
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(foreign.Close)
	dir := filepath.Join(ws, "foreign")
	writeDeclaration(t, dir, AppDeclaration{
		Name: "foreign", Kind: "process", BaseURL: foreign.URL, Health: "/api/ping",
		Actions: []AppActionDeclaration{{Name: "info", Method: "GET", Path: "/api/info"}},
		Start:   &AppStart{Command: []string{os.Args[0], "-test.run=TestHelperProcess"}, Env: map[string]string{"APPS_HELPER": "serve"}},
	})
	if _, err := svc.Register(ctx, dir); err != nil {
		t.Fatal(err)
	}

	out, err := svc.Start(ctx, "foreign", false)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if out.State != "adopted" || out.PID != 0 || !strings.Contains(out.Next, "did not start") {
		t.Errorf("without restart the program is used as is, and the output says so: %+v", out)
	}

	_, err = svc.Start(ctx, "foreign", true)
	if err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Fatalf("restart over a foreign program: err = %v", err)
	}
}

func TestAppsRegisteredFromElsewhereKeepTheirLogUnderTheDataFolder(t *testing.T) {
	svc, _, ws := newService(t)
	app := InnerApp{Name: "elsewhere"}
	inside := svc.logPath(app, ProcessStart{Dir: filepath.Join(ws, ".agentgo", "apps", "elsewhere")})
	if want := filepath.Join(ws, ".agentgo", "apps", "elsewhere", "logs", "server.log"); inside != want {
		t.Errorf("inside the workspace: %s, want %s", inside, want)
	}
	outside := svc.logPath(app, ProcessStart{Dir: t.TempDir()})
	if want := filepath.Join(svc.DataDir, "app-logs", "elsewhere.log"); outside != want {
		t.Errorf("outside the workspace: %s, want %s", outside, want)
	}
}

func TestAFailedVerificationCarriesTheEndOfTheLog(t *testing.T) {
	svc, _, ws := newService(t)
	ctx := context.Background()
	dir := filepath.Join(ws, ".agentgo", "apps", "silent")
	writeDeclaration(t, dir, AppDeclaration{
		Name: "silent", Kind: "process", BaseURL: "http://127.0.0.1:" + freePort(t), Health: "/api/ping",
		Actions: []AppActionDeclaration{{Name: "info", Method: "GET", Path: "/api/info"}},
		Start:   &AppStart{Command: []string{"python", "server.py"}},
	})
	if _, err := svc.Register(ctx, dir); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(dir, "logs", "server.log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte("Traceback: KeyError 'target'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := svc.Verify(ctx, "silent")
	if err != nil {
		t.Fatal(err)
	}
	if out.OK {
		t.Fatal("nothing is listening, so it cannot verify")
	}
	if !strings.Contains(out.LogTail, "KeyError") {
		t.Errorf("log tail = %q", out.LogTail)
	}
}

func TestStopSaysWhenThereWasNothingToStop(t *testing.T) {
	svc, _, _ := newService(t)
	out := svc.Stop("never-started")
	if out.Stopped || !strings.Contains(out.Note, "holds no running copy") {
		t.Errorf("output = %+v", out)
	}
}

// The whole loop the agent runs, through the service and nothing else: create, start, verify, restart,
// stop. Real Python, real process, real HTTP.
func TestTheAgentsLoopThroughTheServiceWithRealPython(t *testing.T) {
	havePython(t)
	svc, _, ws := newService(t)
	ctx := context.Background()

	made, err := svc.Scaffold(ctx, scaffoldInput())
	if err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	first, err := svc.Start(ctx, "report-sender", false)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if first.State != "started" || first.PID == 0 || first.URL != made.BaseURL {
		t.Fatalf("first start = %+v", first)
	}
	if want := filepath.Join(ws, ".agentgo", "apps", "report-sender", "logs", "server.log"); first.LogFile != want {
		t.Errorf("log file = %s, want %s", first.LogFile, want)
	}
	if _, err := os.Stat(first.LogFile); err != nil {
		t.Errorf("the log file does not exist: %v", err)
	}

	again, err := svc.Start(ctx, "report-sender", false)
	if err != nil || again.State != "already_running" || again.PID != first.PID || !strings.Contains(again.Next, "restart") {
		t.Errorf("a second start = %+v err=%v", again, err)
	}

	ver, err := svc.Verify(ctx, "report-sender")
	if err != nil {
		t.Fatal(err)
	}
	if !ver.OK || ver.LogTail != "" {
		t.Fatalf("a fresh scaffold must verify: %+v", ver)
	}

	restarted, err := svc.Start(ctx, "report-sender", true)
	if err != nil || restarted.State != "started" || restarted.PID == first.PID {
		t.Errorf("a restart must run a new process: %+v (first pid %d) err=%v", restarted, first.PID, err)
	}

	if out := svc.Stop("report-sender"); !out.Stopped {
		t.Errorf("stop = %+v", out)
	}
	_, port, _ := strings.Cut(strings.TrimPrefix(made.BaseURL, "http://"), ":")
	waitUntil(t, "the port to close after stop", func() bool { return portClosed(port) })
}
