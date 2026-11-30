package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func withGitHubStub(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	old := githubAPIBase
	githubAPIBase = srv.URL
	t.Cleanup(func() { githubAPIBase = old })
	t.Setenv("GITHUB_TOKEN", "test-token")
}

func TestNormalizeRepo(t *testing.T) {
	cases := map[string]string{
		"wk222/AgentGo":                          "wk222/AgentGo",
		"https://github.com/wk222/AgentGo":       "wk222/AgentGo",
		"https://github.com/wk222/AgentGo.git":   "wk222/AgentGo",
	}
	for in, want := range cases {
		got, err := normalizeRepo(in)
		if err != nil || got != want {
			t.Errorf("normalizeRepo(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeRepo("noslash"); err == nil {
		t.Error("expected error for repo without owner/name shape")
	}
}

func TestGitHubCreatePR(t *testing.T) {
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/repos/wk222/AgentGo/pulls") {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing auth header")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["base"] != "main" {
			t.Errorf("default base = %v, want main", body["base"])
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"number": 42, "url": "https://api.github.com/x", "html_url": "https://github.com/wk222/AgentGo/pull/42", "state": "open"}`)
	})
	r := NewRegistry()
	if err := registerGitHubCreatePR(r); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.tools["github_create_pr"]; !ok {
		t.Fatal("tool not registered")
	}
	res, err := r.InvokeJSON(context.Background(), "github_create_pr", `{"repo":"wk222/AgentGo","title":"t","head":"devin/x"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, `"number":42`) {
		t.Errorf("unexpected result: %s", res)
	}
}

func TestGitHubPRChecksAggregation(t *testing.T) {
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/7"):
			fmt.Fprint(w, `{"head": {"sha": "abc123", "ref": "b"}, "base": {"ref":"main"}}`)
		case strings.Contains(r.URL.Path, "/check-runs"):
			fmt.Fprint(w, `{"check_runs": [
				{"name":"build","status":"completed","conclusion":"success"},
				{"name":"lint","status":"in_progress","conclusion":""},
				{"name":"test","status":"completed","conclusion":"failure"}
			]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	r := NewRegistry()
	if err := registerGitHubPRChecks(r); err != nil {
		t.Fatal(err)
	}
	res, err := r.InvokeJSON(context.Background(), "github_pr_checks", `{"repo":"wk222/AgentGo","number":7}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"pending":1`, `"failing":1`, `"succeeded":1`} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %s in %s", want, res)
		}
	}
}

func TestGitHubMissingToken(t *testing.T) {
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {})
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	r := NewRegistry()
	_ = registerGitHubCreatePR(r)
	res, err := r.InvokeJSON(context.Background(), "github_create_pr", `{"repo":"a/b","title":"t","head":"h"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, "no token") {
		t.Errorf("expected token error, got %s", res)
	}
}
