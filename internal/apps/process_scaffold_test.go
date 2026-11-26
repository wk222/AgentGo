package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleScaffold(dir string) ProcessScaffoldRequest {
	return ProcessScaffoldRequest{
		Name: "report-sender", Description: "Send a report to a chat group.", Dir: dir,
		Actions: []ScaffoldAction{
			{Name: "send", Description: "Send a report. It cannot be recalled.", Mutating: true, Risk: "high",
				Fields: []ScaffoldField{
					{Name: "target", Type: "string", Required: true, Description: "which group"},
					{Name: "text", Type: "string", Required: true, Description: "the message"},
					{Name: "urgent", Type: "boolean", Description: "mark it urgent"},
				}},
			{Name: "targets", Description: "List the groups a report can go to."},
		},
	}
}

func havePython(t *testing.T) {
	t.Helper()
	if _, _, err := resolveProgram(t.TempDir(), []string{"python", "x.py"}); err != nil {
		t.Skipf("no usable Python on this machine: %v", err)
	}
}

func TestScaffoldWritesAnAppThisRuntimeAccepts(t *testing.T) {
	root := t.TempDir()
	res, err := ScaffoldProcessApp(sampleScaffold(filepath.Join(root, "report-sender")))
	if err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	for _, f := range []string{"aap_kit.py", "server.py", "README.md", AppManifestFileName, ".gitignore"} {
		if _, err := os.Stat(filepath.Join(res.Dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	// The declaration goes through the same loader the runtime uses at startup.
	found := DiscoverApps([]string{root})
	if len(found.Problems) != 0 || len(found.Apps) != 1 {
		t.Fatalf("problems=%v apps=%d", found.Problems, len(found.Apps))
	}
	app := found.Apps[0].ToInnerApp()
	send, ok := ProcessActionPolicyOf(app, "send")
	if !ok || !send.Mutating || send.Risk != "high" || send.DryRunParam != "dry_run" {
		t.Errorf("send policy = %+v", send)
	}
	targets, ok := ProcessActionPolicyOf(app, "targets")
	if !ok || targets.Mutating || targets.Risk != "low" {
		t.Errorf("targets policy = %+v (a read must not be asked about)", targets)
	}
	start, ok := ProcessStartOf(app)
	if !ok || start.Dir != res.Dir || len(start.Command) != 2 || start.Command[1] != "server.py" {
		t.Errorf("start = %+v ok=%v", start, ok)
	}
	if res.Port < scaffoldPortLow || res.Port > scaffoldPortHigh || !strings.HasSuffix(res.BaseURL, ":"+itoa(res.Port)) {
		t.Errorf("port %d / base %q", res.Port, res.BaseURL)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// The agent is told every problem at once, for the same reason the apps it builds do.
func TestScaffoldReportsEveryProblemAtOnce(t *testing.T) {
	_, err := ScaffoldProcessApp(ProcessScaffoldRequest{
		Name: "Bad Name", Description: "", Dir: "",
		Actions: []ScaffoldAction{
			{Name: "Send", Description: "x"},
			{Name: "discover", Description: "x"},
			{Name: "ok_one", Description: "", Risk: "catastrophic"},
			{Name: "ok_one", Description: "dup"},
			{Name: "readonly_but_high", Description: "x", Risk: "high"},
			{Name: "typed", Description: "x", Fields: []ScaffoldField{{Name: "id", Type: "string"}, {Name: "n", Type: "int"}}},
		},
	})
	if err == nil {
		t.Fatal("a request with all of these wrong must be refused")
	}
	for _, want := range []string{"Bad Name", "description is empty", "no folder", "(\"Send\") must be lower_snake_case", "reserves", "catastrophic", "declared twice", "read-only but has a high risk", "reserved by the protocol", `type "int"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

// The tool's schema says a field with no type is a string. A model that leaves the type out is doing what the
// schema invites; in the live runs it was refused for it, which cost a round trip and an approval each time.
func TestAFieldWithoutATypeIsAString(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "report-sender")
	req := sampleScaffold(dir)
	req.Actions[0].Fields = []ScaffoldField{
		{Name: "target", Required: true},                   // no type
		{Name: "text", Type: "  ", Required: true},         // blank
		{Name: "urgent", Type: "Boolean"},                  // spelled with a capital
		{Name: "count", Type: "integer", Description: "n"}, // an explicit type is kept
	}
	res, err := ScaffoldProcessApp(req)
	if err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(res.Dir, "server.py"))
	sheet := string(raw)
	for _, want := range []string{`"target": field("string"`, `"text": field("string"`, `"urgent": field("boolean"`, `"count": field("integer"`} {
		if !strings.Contains(sheet, want) {
			t.Errorf("server.py lacks %s", want)
		}
	}
	if req.Actions[0].Fields[0].Type != "" || req.Actions[0].Fields[2].Type != "Boolean" {
		t.Errorf("the caller's request was changed: %+v", req.Actions[0].Fields)
	}
	// A type that is not one of the six is still refused, and says what the choices are.
	req.Actions[0].Fields = []ScaffoldField{{Name: "n", Type: "int"}}
	if _, err := ScaffoldProcessApp(req); err == nil || !strings.Contains(err.Error(), `type "int"`) {
		t.Errorf("an unknown type must still be refused, err = %v", err)
	}
}

// Naming id or dry_run as a field is the commonest way a model gets its first scaffold refused: it means the
// idempotency id, or the id of a record. The refusal has to say both what they are and what to write instead.
func TestTheReservedFieldErrorSaysWhatToWriteInstead(t *testing.T) {
	req := sampleScaffold(filepath.Join(t.TempDir(), "report-sender"))
	req.Actions[0].Fields = append(req.Actions[0].Fields, ScaffoldField{Name: "id"}, ScaffoldField{Name: "dry_run", Type: "boolean"})
	_, err := ScaffoldProcessApp(req)
	if err == nil {
		t.Fatal("id and dry_run are the protocol's and must be refused")
	}
	for _, want := range []string{`field "id" is reserved by the protocol`, `field "dry_run" is reserved by the protocol`,
		"idempotency id", "automatically", "such as task_id"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

// Scaffolding twice must not erase the handlers someone wrote in between.
func TestScaffoldDoesNotClobberAnExistingApp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "report-sender")
	if _, err := ScaffoldProcessApp(sampleScaffold(dir)); err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(dir, "server.py")
	if err := os.WriteFile(server, []byte("# my real handlers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ScaffoldProcessApp(sampleScaffold(dir))
	if err == nil || !strings.Contains(err.Error(), "overwrite") || !strings.Contains(err.Error(), "--sync-declaration") {
		t.Fatalf("second scaffold err = %v, want a refusal that names both ways forward", err)
	}
	if got, _ := os.ReadFile(server); string(got) != "# my real handlers\n" {
		t.Fatalf("server.py was replaced: %q", got)
	}
	req := sampleScaffold(dir)
	req.Overwrite = true
	if _, err := ScaffoldProcessApp(req); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(server); !bytes.Contains(got, []byte("handle_send")) {
		t.Error("overwrite must regenerate the skeleton")
	}
}

func TestScaffoldPicksAFreePortNoOtherAppUses(t *testing.T) {
	used := map[int]bool{scaffoldPortLow: true}
	res, err := ScaffoldProcessApp(func() ProcessScaffoldRequest {
		r := sampleScaffold(filepath.Join(t.TempDir(), "a"))
		r.UsedPorts = used
		return r
	}())
	if err != nil {
		t.Fatal(err)
	}
	if res.Port == scaffoldPortLow {
		t.Error("picked a port another app declares")
	}
	// A port that something is listening on is not free either.
	l, err := net.Listen("tcp", "127.0.0.1:"+itoa(res.Port))
	if err != nil {
		t.Skipf("cannot hold the port to test with: %v", err)
	}
	defer l.Close()
	again, err := choosePort(0, used)
	if err != nil {
		t.Fatal(err)
	}
	if again == res.Port || again == scaffoldPortLow {
		t.Errorf("picked %d, which is taken", again)
	}
	if _, err := choosePort(scaffoldPortLow, used); err == nil {
		t.Error("an explicitly requested port another app declares must be refused")
	}
}

// Descriptions come from a model and can contain anything; none of it may break the generated Python.
func TestTrickyTextDoesNotBreakTheGeneratedPython(t *testing.T) {
	havePython(t)
	nasty := []string{
		`She said "hi" and left`,
		`triple """ quotes and ''' too`,
		`back\slash and trailing\`,
		"line one\nline two",
		`true false null None {} [] # not a comment`,
		`中文说明，含「引号」和 emoji 😀`,
		`{{ template }} {% not %}`,
	}
	for i, text := range nasty {
		dir := filepath.Join(t.TempDir(), "nasty")
		req := sampleScaffold(dir)
		req.Description = text
		req.Actions[0].Description = text
		req.Actions[0].Fields[0].Description = text
		if _, err := ScaffoldProcessApp(req); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
		cmd := exec.Command("python", "-m", "py_compile", filepath.Join(dir, "server.py"), filepath.Join(dir, "aap_kit.py"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%q: the generated Python does not compile:\n%s", text, out)
		}
		// And the text must arrive intact, not merely compile.
		var decl AppDeclaration
		raw, _ := os.ReadFile(filepath.Join(dir, AppManifestFileName))
		if err := json.Unmarshal(raw, &decl); err != nil || decl.Description != text {
			t.Errorf("%q: declaration description = %q (%v)", text, decl.Description, err)
		}
	}
}

func TestPyLiteralKeepsStringsThatLookLikeJSON(t *testing.T) {
	got := pyLiteral(map[string]any{"a": "true", "b": true, "c": []any{}, "d": map[string]any{}, "e": 1.5, "f": nil})
	want := `{"a": "true", "b": True, "c": [], "d": {}, "e": 1.5, "f": None}`
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// The property that makes the whole thing worth having: what the scaffold writes, started for real and
// verified, passes. Nothing here is mocked - it is the Python the agent would start, the supervisor that
// would start it, and the verifier that would judge it.
func TestAScaffoldedAppPassesItsOwnVerification(t *testing.T) {
	havePython(t)
	root := t.TempDir()
	res, err := ScaffoldProcessApp(sampleScaffold(filepath.Join(root, "report-sender")))
	if err != nil {
		t.Fatal(err)
	}
	found := DiscoverApps([]string{root})
	if len(found.Apps) != 1 {
		t.Fatalf("problems = %v", found.Problems)
	}
	app := found.Apps[0].ToInnerApp()
	start, _ := ProcessStartOf(app)

	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	out, err := sup.Start(context.Background(), StartRequest{
		Name: app.Name, BaseURL: res.BaseURL, Health: "/api/ping", Start: start,
		LogPath: filepath.Join(res.Dir, "logs", "server.log"), Ready: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if out.State != "started" {
		t.Fatalf("outcome = %+v", out)
	}

	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{DataDir: filepath.Join(res.Dir, "data")})
	if !rep.OK {
		t.Fatalf("a fresh scaffold must verify clean: %+v", rep)
	}
	for _, id := range []string{"reachable", "discover", "declared_vs_served", "consequences_agree", "validation", "aggregated_errors", "dry_run", "reads", "audit", "descriptions", "start"} {
		if level(t, rep, id) != VerifyPass {
			t.Errorf("%s = %s (%s)", id, level(t, rep, id), detail(rep, id))
		}
	}

	// Idempotency over real HTTP: the same id replays, the same id with another body is a conflict, and
	// neither runs the handler a second time.
	post := func(body map[string]any) (int, map[string]any) {
		raw, _ := json.Marshal(body)
		resp, err := http.Post(res.BaseURL+"/api/send", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&got)
		return resp.StatusCode, got
	}
	first := map[string]any{"target": "team-a", "text": "hello", "id": "msg-1"}
	if code, body := post(first); code != 200 || body["replayed"] != false {
		t.Fatalf("first send = %d %v", code, body)
	}
	if code, body := post(first); code != 200 || body["replayed"] != true {
		t.Errorf("a retry must replay, got %d %v", code, body)
	}
	other := map[string]any{"target": "team-b", "text": "hello", "id": "msg-1"}
	if code, _ := post(other); code != 409 {
		t.Errorf("the same id with another body = %d, want 409", code)
	}

	// --sync-declaration rewrites the declaration from the handlers and changes nothing that matters.
	sync := exec.Command("python", "server.py", "--sync-declaration")
	sync.Dir = res.Dir
	if outp, err := sync.CombinedOutput(); err != nil || !strings.Contains(string(outp), "2 actions") {
		t.Fatalf("sync: %v\n%s", err, outp)
	}
	again := DiscoverApps([]string{root})
	if len(again.Problems) != 0 || len(again.Apps) != 1 || len(again.Apps[0].Actions) != 2 || again.Apps[0].Start == nil || again.Apps[0].BaseURL != res.BaseURL {
		t.Errorf("after sync: problems=%v apps=%+v", again.Problems, again.Apps)
	}
}
