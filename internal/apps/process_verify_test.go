package apps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeApp is a process app whose behaviour each test bends one way, so a check can be shown to fail for
// exactly the reason it names.
type fakeApp struct {
	mu       sync.Mutex
	protocol string
	// served is what discover lists.
	served []map[string]any

	ignoreUnknown bool // a probe with an unknown field is accepted instead of refused
	oneErrorOnly  bool // a refusal lists only the first problem
	noDryRunEcho  bool // a preview does not say it was one
	// A well-formed request is refused with this error code ("" = it is not): the preview of a changing
	// action, or the plain call of a read-only one. refuseStatus is the HTTP status of that refusal (400 when
	// zero) and refuseAlso a second error code carried by the same refusal.
	refusePreview string
	refuseRead    string
	refuseStatus  int
	refuseAlso    string
	refuseOnly    string // when set, only the action at this path is refused

	// auditDir, when set, is where the app records each call; auditOnlyRefusals models the bug of
	// recording the refusals and forgetting the calls that went through.
	auditDir          string
	auditOnlyRefusals bool

	gets, posts, real int
}

func (f *fakeApp) record(refused bool) {
	if f.auditDir == "" || (f.auditOnlyRefusals && !refused) {
		return
	}
	file, err := os.OpenFile(filepath.Join(f.auditDir, "audit.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(`{"ok":` + map[bool]string{true: "false", false: "true"}[refused] + "}\n")
}

func (f *fakeApp) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets++
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/discover", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets++
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"protocol": f.protocol, "actions": f.served})
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets++
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "count": 0})
	})
	mux.HandleFunc("/api/send", f.post(map[string]bool{"target": true, "text": true}, true))
	mux.HandleFunc("/api/archive", f.post(map[string]bool{"target": true, "text": true}, true)) // served only when a test lists it
	mux.HandleFunc("/api/lookup", f.post(map[string]bool{"query": false}, false))
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// post is a small aap/1 refusal-and-preview implementation. fields maps a field to whether it is required.
func (f *fakeApp) post(fields map[string]bool, mutating bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		var errs []map[string]any
		for k := range body {
			if _, known := fields[k]; !known && k != "id" && k != "dry_run" && !f.ignoreUnknown {
				errs = append(errs, map[string]any{"path": k, "code": "unknown_field", "message": "no such field"})
			}
		}
		if !(f.oneErrorOnly && len(errs) > 0) {
			for k, required := range fields {
				if _, has := body[k]; required && !has {
					errs = append(errs, map[string]any{"path": k, "code": "required", "message": "required"})
				}
			}
			if _, has := body["id"]; mutating && !has {
				errs = append(errs, map[string]any{"path": "id", "code": "required", "message": "required"})
			}
		}
		f.record(len(errs) > 0)
		if len(errs) > 0 {
			writeJSON(w, 400, map[string]any{"ok": false, "errors": errs})
			return
		}
		dry, _ := body["dry_run"].(bool)
		if code := f.refusal(mutating, dry); code != "" && (f.refuseOnly == "" || f.refuseOnly == r.URL.Path) {
			refusal := []map[string]any{{"path": "target", "code": code, "message": "no such target"}}
			if f.refuseAlso != "" {
				refusal = append(refusal, map[string]any{"path": "text", "code": f.refuseAlso, "message": "also wrong"})
			}
			status := f.refuseStatus
			if status == 0 {
				status = 400
			}
			writeJSON(w, status, map[string]any{"ok": false, "errors": refusal})
			return
		}
		if !dry && mutating {
			f.real++ // only a change counts: reading a read-only action for real is what a verification does
		}
		out := map[string]any{"ok": true, "dry_run": dry, "replayed": false}
		if f.noDryRunEcho {
			out["dry_run"] = false
		}
		writeJSON(w, 200, out)
	}
}

// refusal is the error code a well-formed request is refused with, if any: the preview of a changing action
// carries refusePreview, the plain call of a read-only one refuseRead; nothing else is ever refused.
func (f *fakeApp) refusal(mutating, dry bool) string {
	switch {
	case mutating && dry:
		return f.refusePreview
	case !mutating && !dry:
		return f.refuseRead
	}
	return ""
}

func servedActions() []map[string]any {
	return []map[string]any{
		{"name": "send", "mutating": true, "read_only": false, "risk": "high",
			"fields":  map[string]any{"target": map[string]any{"required": true}, "text": map[string]any{"required": true}},
			"example": map[string]any{"target": "team-a", "text": "hi", "id": "unique-id-per-request"}},
		{"name": "lookup", "mutating": false, "read_only": true, "risk": "low",
			"fields": map[string]any{"query": map[string]any{"required": false}}, "example": map[string]any{"query": "x"}},
		{"name": "status", "mutating": false, "read_only": true, "risk": "low"},
	}
}

func newFake(t *testing.T) (*fakeApp, *httptest.Server) {
	t.Helper()
	f := &fakeApp{protocol: "aap/1", served: servedActions()}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return f, srv
}

// declFor builds the declaration an author would write for the fake app.
func declFor(base string, mutate func(*AppDeclaration)) InnerApp {
	d := AppDeclaration{
		SchemaVersion: 1, Name: "fake", Description: "a fake", Kind: "process", BaseURL: base,
		Discover: "/api/discover", Health: "/api/ping",
		Start: &AppStart{Command: []string{"python", "server.py"}},
		Actions: []AppActionDeclaration{
			{Name: "send", Method: "POST", Path: "/api/send", Description: "send", Risk: "high", Mutating: true, DryRunParam: "dry_run"},
			{Name: "lookup", Method: "POST", Path: "/api/lookup", Description: "look up", ReadOnly: true},
			{Name: "status", Method: "GET", Path: "/api/status", Description: "count"},
		},
		Source: filepath.Join(os.TempDir(), "agentgo-app.json"),
	}
	if mutate != nil {
		mutate(&d)
	}
	return d.ToInnerApp()
}

func level(t *testing.T, rep VerifyReport, id string) VerifyLevel {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c.Level
		}
	}
	t.Fatalf("no check %q in %+v", id, rep.Checks)
	return ""
}

func detail(rep VerifyReport, id string) string {
	for _, c := range rep.Checks {
		if c.ID == id {
			return c.Detail + " | " + c.Fix
		}
	}
	return ""
}

func TestAnAppThatKeepsTheProtocolPassesEveryCheck(t *testing.T) {
	f, srv := newFake(t)
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if !rep.OK || rep.Failed != 0 || rep.Warned != 0 {
		t.Fatalf("report = %+v", rep)
	}
	for _, id := range []string{"reachable", "discover", "declared_vs_served", "consequences_agree", "validation", "aggregated_errors", "dry_run", "reads"} {
		if level(t, rep, id) != VerifyPass {
			t.Errorf("%s = %s, want pass", id, level(t, rep, id))
		}
	}
	// The property that makes it safe to run on an app nobody has reviewed: it never makes a real change.
	if f.real != 0 {
		t.Errorf("verification made %d real mutating calls; it may only probe, preview and read", f.real)
	}
}

func TestAnActionNobodyDeclaredOrNobodyServesIsAFailure(t *testing.T) {
	_, srv := newFake(t)
	// "extra" is declared but the app does not serve it; "lookup" is served but not declared.
	app := declFor(srv.URL, func(d *AppDeclaration) {
		d.Actions = append(d.Actions[:1], d.Actions[2:]...) // drop lookup
		d.Actions = append(d.Actions, AppActionDeclaration{Name: "extra", Path: "/api/extra", ReadOnly: true})
	})
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if level(t, rep, "declared_vs_served") != VerifyFail {
		t.Fatalf("report = %+v", rep.Checks)
	}
	d := detail(rep, "declared_vs_served")
	for _, want := range []string{"extra", "lookup", "--sync-declaration"} {
		if !strings.Contains(d, want) {
			t.Errorf("detail %q lacks %q", d, want)
		}
	}
}

// The dangerous mismatch: the app knows an action sends, the declaration calls it a read, and the approval
// layer - which only reads the declaration - lets it through unasked.
func TestADeclarationSofterThanTheAppIsAFailure(t *testing.T) {
	_, srv := newFake(t)
	app := declFor(srv.URL, func(d *AppDeclaration) {
		d.Actions[0] = AppActionDeclaration{Name: "send", Method: "GET", Path: "/api/send", Description: "send"}
	})
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if level(t, rep, "consequences_agree") != VerifyFail {
		t.Fatalf("report = %+v", rep.Checks)
	}
	if d := detail(rep, "consequences_agree"); !strings.Contains(d, "send") || !strings.Contains(d, "nobody is asked") {
		t.Errorf("detail = %q", d)
	}
	if rep.OK {
		t.Error("an understated declaration must fail the verification")
	}
}

func TestAnOverCautiousDeclarationOnlyWarns(t *testing.T) {
	_, srv := newFake(t)
	app := declFor(srv.URL, func(d *AppDeclaration) {
		// lookup is POST without read_only, so it would be asked about although the app says it reads.
		d.Actions[1] = AppActionDeclaration{Name: "lookup", Method: "POST", Path: "/api/lookup", Description: "look up"}
	})
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if level(t, rep, "consequences_agree") != VerifyWarn || !rep.OK {
		t.Errorf("level = %s ok = %v", level(t, rep, "consequences_agree"), rep.OK)
	}
}

func TestAnAppThatSwallowsATypoIsAFailure(t *testing.T) {
	f, srv := newFake(t)
	f.ignoreUnknown = true
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if level(t, rep, "validation") != VerifyFail || !strings.Contains(detail(rep, "validation"), "aap_kit") {
		t.Errorf("validation = %s / %s", level(t, rep, "validation"), detail(rep, "validation"))
	}
}

func TestOneErrorPerRoundTripIsAFailure(t *testing.T) {
	f, srv := newFake(t)
	f.oneErrorOnly = true
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if level(t, rep, "aggregated_errors") != VerifyFail {
		t.Fatalf("report = %+v", rep.Checks)
	}
	if d := detail(rep, "aggregated_errors"); !strings.Contains(d, "send") || !strings.Contains(d, "target") {
		t.Errorf("detail = %q, want it to name the action and the field that was not reported", d)
	}
}

func TestAPreviewThatDoesNotSayItWasOneIsAFailure(t *testing.T) {
	f, srv := newFake(t)
	f.noDryRunEcho = true
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if level(t, rep, "dry_run") != VerifyFail || !strings.Contains(detail(rep, "dry_run"), "really run") {
		t.Errorf("dry_run = %s / %s", level(t, rep, "dry_run"), detail(rep, "dry_run"))
	}
}

// A verification runs on an app that holds no data yet, with each action's own example. The live runs that
// failed their first verification all failed on that: the example was not something the app's own checks
// accept (a target outside the allow-list, fields that exclude each other), or it named an id or a file that
// does not exist yet. The first is the app's fault; the second says nothing against it.
func TestAnExampleTheAppRefusesForItsOwnReasonIsAFailure(t *testing.T) {
	for _, code := range []string{"not_allowed", "conflict", "required", "notfound", "not_found_yet"} {
		t.Run("preview "+code, func(t *testing.T) {
			f, srv := newFake(t)
			f.refusePreview = code
			rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
			if level(t, rep, "dry_run") != VerifyFail || rep.OK {
				t.Fatalf("a preview refused as %q must fail the verification: %+v", code, rep.Checks)
			}
			d := detail(rep, "dry_run")
			for _, want := range []string{"send", "400", code, "valid request"} {
				if !strings.Contains(d, want) {
					t.Errorf("detail %q lacks %q", d, want)
				}
			}
		})
		t.Run("read "+code, func(t *testing.T) {
			f, srv := newFake(t)
			f.refuseRead = code
			rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
			if level(t, rep, "reads") != VerifyFail || rep.OK {
				t.Fatalf("a read refused as %q must fail the verification: %+v", code, rep.Checks)
			}
			if d := detail(rep, "reads"); !strings.Contains(d, "lookup") || !strings.Contains(d, code) {
				t.Errorf("detail %q should name the action and the code", d)
			}
		})
	}
}

// An example that names something that is not there yet is not exercised and not failed, whatever the app
// calls the missing thing as long as the code says not_found, and whether it answers 400 or 404.
func TestAnExampleThatNamesSomethingNotThereYetIsNotAFailure(t *testing.T) {
	for _, status := range []int{0, 400, 404} {
		for _, code := range []string{"not_found", "file_not_found", "task_not_found"} {
			statusName := "default status"
			if status != 0 {
				statusName = http.StatusText(status)
			}
			name := code + "/" + statusName
			t.Run("preview "+name, func(t *testing.T) {
				f, srv := newFake(t)
				f.refusePreview, f.refuseStatus = code, status
				rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
				if !rep.OK || rep.Failed != 0 {
					t.Fatalf("a preview of something not there yet failed the verification: %+v", rep.Checks)
				}
				if level(t, rep, "dry_run") != VerifySkip {
					t.Errorf("dry_run = %s, want skip: the only changing action was never actually previewed", level(t, rep, "dry_run"))
				}
				d := detail(rep, "dry_run")
				for _, want := range []string{"send", code, "does not exist yet"} {
					if !strings.Contains(d, want) {
						t.Errorf("detail %q lacks %q", d, want)
					}
				}
				if f.real != 0 {
					t.Errorf("%d real changes were made", f.real)
				}
			})
			t.Run("read "+name, func(t *testing.T) {
				f, srv := newFake(t)
				f.refuseRead, f.refuseStatus = code, status
				rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
				if !rep.OK || rep.Failed != 0 {
					t.Fatalf("a read of something not there yet failed the verification: %+v", rep.Checks)
				}
				// lookup was refused, status was answered: the check passes and says which one was not exercised.
				if level(t, rep, "reads") != VerifyPass {
					t.Errorf("reads = %s, want pass", level(t, rep, "reads"))
				}
				d := detail(rep, "reads")
				for _, want := range []string{"lookup", code, "does not exist yet"} {
					if !strings.Contains(d, want) {
						t.Errorf("detail %q lacks %q", d, want)
					}
				}
			})
		}
	}
}

// A preview that was run and answered is still reported as run when another action's example names something
// that is not there: the check passes and says which one was not exercised.
func TestPreviewsThatPassAreNotHiddenByOneThatNamesSomethingNotThereYet(t *testing.T) {
	f, srv := newFake(t)
	f.served = append(servedActions(), map[string]any{"name": "archive", "mutating": true, "read_only": false, "risk": "high",
		"fields":  map[string]any{"target": map[string]any{"required": true}, "text": map[string]any{"required": true}},
		"example": map[string]any{"target": "team-a", "text": "hi", "id": "unique-id-per-request"}})
	f.refusePreview, f.refuseOnly = "not_found", "/api/archive"
	app := declFor(srv.URL, func(d *AppDeclaration) {
		d.Actions = append(d.Actions, AppActionDeclaration{Name: "archive", Method: "POST", Path: "/api/archive",
			Description: "archive", Risk: "high", Mutating: true, DryRunParam: "dry_run"})
	})
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if !rep.OK || level(t, rep, "dry_run") != VerifyPass {
		t.Fatalf("one preview ran and passed, the other named something not there: %+v", rep.Checks)
	}
	d := detail(rep, "dry_run")
	for _, want := range []string{"2 actions", "archive", "does not exist yet"} {
		if !strings.Contains(d, want) {
			t.Errorf("detail %q lacks %q", d, want)
		}
	}
	if strings.Contains(d, "send") {
		t.Errorf("detail %q names the preview that did run as if it had not", d)
	}
}

// One error that is not about a missing thing makes the refusal the app's own: "this id is not there, and the
// text is too long" is a request the app's checks do not accept.
func TestARefusalThatAlsoCarriesAnotherProblemIsStillAFailure(t *testing.T) {
	f, srv := newFake(t)
	f.refusePreview, f.refuseAlso = "not_found", "too_long"
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if level(t, rep, "dry_run") != VerifyFail || rep.OK {
		t.Fatalf("a refusal that carries another problem must fail the verification: %+v", rep.Checks)
	}
}

// What counts as "not there" is the answer's own code, not the status line or the prose: a handler that crashes,
// or a 200 that says it did not work, is not an example pointing at nothing.
func TestOnlyARefusalWithANotFoundCodeCountsAsNotThereYet(t *testing.T) {
	refusal := func(status int, body string) reply {
		var obj map[string]any
		_ = json.Unmarshal([]byte(body), &obj)
		return reply{status: status, body: []byte(body), obj: obj}
	}
	notFound := `{"ok": false, "errors": [{"path": "id", "code": "not_found", "message": "no such task"}]}`
	cases := []struct {
		name string
		r    reply
		want bool
	}{
		{"400 not_found", refusal(400, notFound), true},
		{"404 not_found", refusal(404, notFound), true},
		{"a code that ends in _not_found", refusal(400, `{"ok": false, "errors": [{"code": "file_not_found"}]}`), true},
		{"every error says so", refusal(400, `{"ok": false, "errors": [{"code": "not_found"}, {"code": "task_not_found"}]}`), true},
		{"a server error", refusal(500, `{"ok": false, "errors": [{"code": "not_found"}]}`), false},
		{"a handler bug that mentions it in prose", refusal(500, `{"ok": false, "errors": [{"code": "handler_error", "message": "not_found"}]}`), false},
		{"a 200 that says it failed", refusal(200, `{"ok": false, "errors": [{"code": "not_found"}]}`), false},
		{"a 200", refusal(200, `{"ok": true}`), false},
		{"an answer that says it worked while listing errors", refusal(400, `{"ok": true, "errors": [{"code": "not_found"}]}`), false},
		{"another code", refusal(400, `{"ok": false, "errors": [{"code": "not_allowed", "message": "not_found"}]}`), false},
		{"a lookalike code", refusal(400, `{"ok": false, "errors": [{"code": "notfound"}]}`), false},
		{"a code that only contains it", refusal(400, `{"ok": false, "errors": [{"code": "not_found_yet"}]}`), false},
		{"one of two errors is something else", refusal(400, `{"ok": false, "errors": [{"code": "not_found"}, {"code": "required"}]}`), false},
		{"no errors listed", refusal(400, `{"ok": false}`), false},
		{"an answer that is not JSON", refusal(404, `<html>404</html>`), false},
		{"unknown_action is a wrong path, not a missing thing", refusal(404, `{"ok": false, "errors": [{"code": "unknown_action"}]}`), false},
	}
	for _, c := range cases {
		if _, got := notThereYet(c.r); got != c.want {
			t.Errorf("%s: notThereYet = %v, want %v", c.name, got, c.want)
		}
	}
}

// A program that does not promise to refuse what it does not understand must not be sent anything it
// might act on. Reachability and the declaration are all that can be checked without that promise.
func TestAProgramOutsideTheProtocolIsNeverSentARequestBody(t *testing.T) {
	f, srv := newFake(t)
	f.protocol = "something-else/2"
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if f.posts != 0 {
		t.Fatalf("%d POSTs were sent to a program that does not speak aap/1", f.posts)
	}
	if level(t, rep, "protocol") != VerifySkip {
		t.Errorf("protocol = %s, want skip with the reason", level(t, rep, "protocol"))
	}
	if level(t, rep, "reachable") != VerifyPass || level(t, rep, "declared_vs_served") != VerifyPass {
		t.Error("the checks that need no probe must still run")
	}
}

func TestAnAppThatIsNotRunningStopsAtReachability(t *testing.T) {
	_, srv := newFake(t)
	app := declFor(srv.URL, nil)
	srv.Close()
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if rep.OK || len(rep.Checks) != 1 || rep.Checks[0].ID != "reachable" || rep.Checks[0].Level != VerifyFail {
		t.Fatalf("report = %+v", rep)
	}
	if !strings.Contains(rep.Checks[0].Fix, "start_process_app") {
		t.Errorf("fix = %q", rep.Checks[0].Fix)
	}
}

func TestMissingDescriptionsAndStartAreWarningsNotFailures(t *testing.T) {
	_, srv := newFake(t)
	app := declFor(srv.URL, func(d *AppDeclaration) {
		d.Start = nil
		d.Actions[2].Description = ""
	})
	rep := VerifyProcessApp(context.Background(), app, VerifyOptions{})
	if !rep.OK || level(t, rep, "descriptions") != VerifyWarn || level(t, rep, "start") != VerifyWarn {
		t.Errorf("report = %+v", rep.Checks)
	}
}

// The trail is reconciled with what the verification sent, not merely looked for. A file that has lines in
// it proves nothing if the calls that went through are the ones missing.
func TestTheAuditTrailIsReconciledWithTheCallsThatWereMade(t *testing.T) {
	cases := []struct {
		name     string
		audit    bool
		onlyBad  bool
		seed     bool
		wantPass bool
	}{
		{"records nothing", false, false, false, false},
		{"records every call", true, false, false, true},
		{"records only the refusals", true, true, false, false},
		// A trail that already had history must not make an app that records nothing look fine.
		{"records nothing but has history", false, false, true, false},
		{"records every call and has history", true, false, true, true},
	}
	for _, c := range cases {
		f, srv := newFake(t)
		dir := t.TempDir()
		if c.audit {
			f.auditDir = dir
		}
		f.auditOnlyRefusals = c.onlyBad
		if c.seed {
			if err := os.WriteFile(filepath.Join(dir, "audit.jsonl"), []byte("{\"old\":1}\n{\"old\":2}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{DataDir: dir})
		if got := level(t, rep, "audit") == VerifyPass; got != c.wantPass {
			t.Errorf("%s: audit = %s (%s), want pass=%v", c.name, level(t, rep, "audit"), detail(rep, "audit"), c.wantPass)
		}
	}
}
