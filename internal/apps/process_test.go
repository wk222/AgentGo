package apps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// processApp builds an app record pointed at a test server.
func processApp(baseURL string, mutate func(*AppDeclaration)) InnerApp {
	d := AppDeclaration{
		SchemaVersion: 1,
		Name:          "wechat-report",
		Description:   "Send reports to WeChat groups.",
		Kind:          "process",
		BaseURL:       baseURL,
		Discover:      "/api/dispatch/targets",
		Actions: []AppActionDeclaration{
			{Name: "dispatch", Method: "POST", Path: "/api/dispatch", WaitParam: "wait", DefaultWait: 30, Risk: "high", Mutating: true},
			{Name: "status", Method: "GET", Path: "/api/dispatch/status", Risk: "low"},
		},
	}
	if mutate != nil {
		mutate(&d)
	}
	d.Source = "(test)"
	return d.ToInnerApp()
}

// The whole point of the kind: a process app runs when it is asked to, and the payload arrives unchanged.
// This adapter does not reinterpret an app's own protocol - that would be a second place for the same
// schema to be wrong.
func TestAProcessAppIsCalledThroughItsDeclaredAction(t *testing.T) {
	var gotPath, gotMethod, gotBody, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod, gotQuery = r.URL.Path, r.Method, r.URL.RawQuery
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"ok":true,"status":"ok"}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{
		Action:      "dispatch",
		PayloadJSON: `{"version":1,"messages":[{"to":"群A","items":[{"type":"text","text":"hello"}]}]}`,
	})
	if res.Error != "" {
		t.Fatalf("error: %s", res.Error)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/dispatch" {
		t.Fatalf("%s %s", gotMethod, gotPath)
	}
	// The wait parameter is what turns "queued" into "done" for an app that does real work.
	if !strings.Contains(gotQuery, "wait=30") {
		t.Errorf("query = %q, want the declared default wait", gotQuery)
	}
	// The payload is the app's own JSON, byte for byte.
	if !strings.Contains(gotBody, `"群A"`) || !strings.Contains(gotBody, `"hello"`) {
		t.Errorf("body = %s", gotBody)
	}
	if !strings.Contains(res.Output, `"ok":true`) {
		t.Errorf("output = %s", res.Output)
	}
	if res.Kind != "process" {
		t.Errorf("kind = %q", res.Kind)
	}
}

// Only declared actions are callable. Forwarding an undeclared name would let the model reach any path the
// app exposes, including the ones it keeps for its own UI.
func TestAnUndeclaredActionIsRefused(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "/etc/passwd"})
	if res.Error == "" {
		t.Fatal("an undeclared action was forwarded")
	}
	if called {
		t.Error("the server was reached for an undeclared action")
	}
	if !strings.Contains(res.Error, "dispatch") {
		t.Errorf("the error should name what is available: %s", res.Error)
	}
}

// Discovery is the model's way to learn what it may ask for. It is answered from the app's own endpoint,
// so the answer cannot drift from what the app actually allows.
func TestDiscoverReachesTheAppsOwnEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/dispatch/targets" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"chats":[{"name":"群A"}],"allow_at_all":false}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "discover"})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if !strings.Contains(res.Output, "群A") {
		t.Errorf("output = %s", res.Output)
	}
}

// info answers without touching the network, so a status view works when the app is not running.
func TestInfoDoesNotNeedTheApp(t *testing.T) {
	app := processApp("http://127.0.0.1:1", nil) // nothing is listening there
	res := Invoke(context.Background(), app, nil, InvokeRequest{})
	if res.Error != "" {
		t.Fatalf("info reached the network: %s", res.Error)
	}
	names, _ := res.Meta["actions"].([]string)
	found := false
	for _, n := range names {
		if n == "dispatch" {
			found = true
		}
	}
	if !found {
		t.Fatalf("actions = %v", res.Meta["actions"])
	}
}

// An app's rejection is information, not a failure of this layer: it already says which field was wrong
// and what to do. Replacing that with "HTTP 400" would throw away the only useful part.
func TestARejectionIsPassedThroughWithItsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"errors":[{"path":"messages[0].items[1].path","code":"path_not_allowed"}]}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "dispatch", PayloadJSON: `{}`})
	if res.Error == "" {
		t.Fatal("a 400 was treated as success")
	}
	if !strings.Contains(res.Error, "path_not_allowed") {
		t.Errorf("error = %s, want the app's own explanation", res.Error)
	}
	if res.Meta["status"] != http.StatusBadRequest {
		t.Errorf("status = %v", res.Meta["status"])
	}
}

// A process app needs nothing from this runtime's runner, so it works before a model is configured. That is
// the one kind that can run during startup.
func TestAProcessAppDoesNotNeedARunner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "dispatch", PayloadJSON: `{}`})
	if res.Error != "" {
		t.Fatalf("a process app was refused for want of a runner: %s", res.Error)
	}
}

// A disabled app is not called: the declaration exists so it shows up in a list, not so it keeps working.
func TestADisabledAppIsRefused(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	app.Enabled = false
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "dispatch"})
	if res.Error == "" {
		t.Fatal("a disabled app was invoked")
	}
	if called {
		t.Error("the disabled app's server was reached")
	}
}

// An app that declares no base URL cannot be called, and saying so beats a URL parse error nobody can act
// on.
func TestAnAppWithoutABaseURLIsReported(t *testing.T) {
	app := InnerApp{Name: "x", Kind: "process", Enabled: true}
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "dispatch"})
	if res.Error == "" || !strings.Contains(res.Error, "base_url") {
		t.Fatalf("error = %s", res.Error)
	}
}

// A GET action sends its arguments as a query, because a GET with a JSON body is not something servers
// agree on.
func TestAGetActionDoesNotSendABody(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "status", PayloadJSON: `{"id":"a1"}`})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if strings.TrimSpace(gotBody) != "" {
		t.Errorf("a GET sent a body: %s", gotBody)
	}
}

// The exported action list is what the model sees, and it must match what the declaration allows.
func TestTheExportListMatchesTheDeclaredActions(t *testing.T) {
	app := processApp("http://127.0.0.1:1", nil)
	b, err := json.Marshal(app.Exports)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"dispatch", "status"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("exports %s missing %q", b, want)
		}
	}
}
