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
	refusePreview bool // a preview of a request that is well-formed is refused for a reason of the app's own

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
		if dry && f.refusePreview {
			writeJSON(w, 400, map[string]any{"ok": false, "errors": []map[string]any{
				{"path": "target", "code": "not_found", "message": "no such target"}}})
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

// The live runs that failed their first verification all failed here: the example named an id that does not exist
// on an app with no data, the handler refused the preview, and verification reads a refusal as "not previewable".
// The cheat sheet at the top of server.py says so up front; this keeps that statement true.
func TestAPreviewThatIsRefusedForTheAppsOwnReasonIsAFailure(t *testing.T) {
	f, srv := newFake(t)
	f.refusePreview = true
	rep := VerifyProcessApp(context.Background(), declFor(srv.URL, nil), VerifyOptions{})
	if level(t, rep, "dry_run") != VerifyFail || rep.OK {
		t.Fatalf("a refused preview must fail the verification: %+v", rep.Checks)
	}
	d := detail(rep, "dry_run")
	for _, want := range []string{"send", "400", "not_found", "valid request"} {
		if !strings.Contains(d, want) {
			t.Errorf("detail %q lacks %q", d, want)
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
