package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// builtinActionServer records every path it is asked for, so a test can say what was and was not reached.
func builtinActionServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"path":"` + r.URL.Path + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

// A declared app lists the actions it exports, and the model is told to call discover first. The tools that
// carry the call put the same word in both the capability and the action field (invoke_app_capability), or in the
// capability field alone (invoke_inner_app), so every one of those spellings has to get through.
func TestInfoAndDiscoverAreAnsweredEvenWhenTheAppListsItsExports(t *testing.T) {
	srv, reached := builtinActionServer(t)
	app := InnerApp{
		Name: "bridge", Kind: "process", Enabled: true, Exports: []string{"send"},
		Metadata: map[string]string{
			"process.base_url":    srv.URL,
			"process.discover":    "/api/discover",
			"process.action.send": "POST /api/send",
		},
	}

	for name, req := range map[string]InvokeRequest{
		"capability and action (invoke_app_capability)": {Capability: "discover", Action: "discover"},
		"capability only (invoke_inner_app)":            {Capability: "discover"},
		"action only":                                   {Action: "discover"},
	} {
		res := Invoke(context.Background(), app, nil, req)
		if res.Error != "" {
			t.Errorf("discover by %s was refused: %s", name, res.Error)
			continue
		}
		if !strings.Contains(res.Output, "/api/discover") {
			t.Errorf("discover by %s did not reach the app's own endpoint: %q", name, res.Output)
		}
	}

	before := len(reached())
	for name, req := range map[string]InvokeRequest{
		"capability and action": {Capability: "info", Action: "info"},
		"capability only":       {Capability: "info"},
		"nothing at all":        {},
	} {
		res := Invoke(context.Background(), app, nil, req)
		if res.Error != "" {
			t.Errorf("info by %s was refused: %s", name, res.Error)
			continue
		}
		if actions, _ := res.Meta["actions"].([]string); !containsString(actions, "send") {
			t.Errorf("info by %s does not list the declared action: %v", name, res.Meta["actions"])
		}
	}
	if got := len(reached()); got != before {
		t.Errorf("info reached the network %d time(s); it describes the app without a call", got-before)
	}
}

// The exemption is for those two names and nothing else. The exports list still narrows what may be called,
// and a built-in name in one field must not open the other.
func TestTheExemptionForInfoAndDiscoverOpensNothingElse(t *testing.T) {
	srv, reached := builtinActionServer(t)
	app := InnerApp{
		Name: "bridge", Kind: "process", Enabled: true, Exports: []string{"send"},
		Metadata: map[string]string{
			"process.base_url":      srv.URL,
			"process.discover":      "/api/discover",
			"process.action.send":   "POST /api/send",
			"process.action.hidden": "POST /api/hidden",
		},
	}

	for name, req := range map[string]InvokeRequest{
		"an undeclared capability":                     {Capability: "other"},
		"a declared but unexported action":             {Capability: "hidden", Action: "hidden"},
		"an unexported action named in the action":     {Action: "hidden"},
		"discover in the capability, hidden in action": {Capability: "discover", Action: "hidden"},
		"info in the capability, a path in the action": {Capability: "info", Action: "/api/secret"},
		"hidden in the capability, send in the action": {Capability: "hidden", Action: "send", PayloadJSON: `{}`},
	} {
		res := Invoke(context.Background(), app, nil, req)
		if res.Error == "" {
			t.Errorf("%s was let through: %q", name, res.Output)
		}
	}
	if got := reached(); len(got) != 0 {
		t.Errorf("a refused call still reached the app: %v", got)
	}

	// What the app exports still works, by every spelling the tools use.
	for name, req := range map[string]InvokeRequest{
		"capability and action": {Capability: "send", Action: "send", PayloadJSON: `{}`},
		"capability only":       {Capability: "send", PayloadJSON: `{}`},
		"action only":           {Action: "send", PayloadJSON: `{}`},
	} {
		res := Invoke(context.Background(), app, nil, req)
		if res.Error != "" {
			t.Errorf("the exported action by %s was refused: %s", name, res.Error)
		}
	}
	if got := reached(); len(got) != 3 {
		t.Errorf("expected the three exported calls to arrive, got %v", got)
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
