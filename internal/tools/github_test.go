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
		"wk222/AgentGo":                        "wk222/AgentGo",
		"https://github.com/wk222/AgentGo":     "wk222/AgentGo",
		"https://github.com/wk222/AgentGo.git": "wk222/AgentGo",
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

func TestGitHubCreatePRInfersRepoAndHeadFromWorkspace(t *testing.T) {
	root := initGitRepo(t)
	if stdout, stderr, err := runGitCommand(context.Background(), root, "remote", "add", "origin", "git@github.com:wk222/AgentGo.git"); err != nil {
		t.Fatalf("remote add: %v stdout=%q stderr=%q", err, stdout, stderr)
	}
	branch, err := currentGitBranch(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	var seen map[string]any
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/repos/wk222/AgentGo/pulls") {
			t.Errorf("unexpected repo path %s", r.URL.Path)
		}
		seen = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&seen)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"number":43,"url":"https://api.github.com/x","html_url":"https://github.com/wk222/AgentGo/pull/43","state":"open"}`)
	})
	r := NewRegistry()
	if err := registerGitHubCreatePR(r, root); err != nil {
		t.Fatal(err)
	}
	res, err := r.InvokeJSON(context.Background(), "github_create_pr", `{"title":"infer me"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, `"number":43`) {
		t.Fatalf("unexpected result: %s", res)
	}
	if seen["head"] != branch {
		t.Fatalf("head = %v, want current branch %q (body %#v)", seen["head"], branch, seen)
	}
	if seen["base"] != "main" {
		t.Fatalf("base = %v, want main", seen["base"])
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

func TestGitHubPRFilesAndReviewSummary(t *testing.T) {
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/7/files"):
			fmt.Fprint(w, `[
				{"filename":"internal/a.go","status":"modified","additions":8,"deletions":2,"changes":10,"patch":"@@ -1 +1 @@\n-old\n+new"},
				{"filename":"internal/b.go","status":"added","additions":4,"deletions":0,"changes":4,"patch":"@@\n+new"}
			]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/7/reviews"):
			fmt.Fprint(w, `[
				{"state":"APPROVED","body":"ok","submitted_at":"2026-01-01T00:00:00Z","user":{"login":"alice"}},
				{"state":"CHANGES_REQUESTED","body":"fix test","submitted_at":"2026-01-01T01:00:00Z","user":{"login":"bob"}}
			]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/7/comments"):
			fmt.Fprint(w, `[{"path":"internal/a.go"},{"path":"internal/a.go"},{"path":"internal/b.go"}]`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	r := NewRegistry()
	if err := registerGitHubPRFiles(r); err != nil {
		t.Fatal(err)
	}
	if err := registerGitHubPRReviewSummary(r); err != nil {
		t.Fatal(err)
	}
	files, err := r.InvokeJSON(context.Background(), "github_pr_files", `{"repo":"wk222/AgentGo","number":7}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"count":2`, `"total_additions":12`, `"total_deletions":2`, `internal/a.go`} {
		if !strings.Contains(files, want) {
			t.Errorf("files missing %s in %s", want, files)
		}
	}
	statOnly, err := r.InvokeJSON(context.Background(), "github_pr_files", `{"repo":"wk222/AgentGo","number":7,"stat_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(statOnly, `"patch"`) {
		t.Errorf("stat_only should omit patch excerpts: %s", statOnly)
	}
	summary, err := r.InvokeJSON(context.Background(), "github_pr_review_summary", `{"repo":"wk222/AgentGo","number":7}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"approved":1`, `"changes_requested":1`, `"inline_comments":3`, `internal/a.go`} {
		if !strings.Contains(summary, want) {
			t.Errorf("review summary missing %s in %s", want, summary)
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

func TestJobIDFromHTMLURL(t *testing.T) {
	cases := map[string]int64{
		"https://github.com/wk222/AgentGo/actions/runs/4652/job/142209028451": 142209028451,
		"https://github.com/x/y/actions/runs/1/job/99?check_suite_focus=true": 99,
		"https://github.com/x/y/pull/42":                                      0,
		"":                                                                    0,
	}
	for in, want := range cases {
		if got := jobIDFromHTMLURL(in); got != want {
			t.Errorf("jobIDFromHTMLURL(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestGitHubActionsLogsTail(t *testing.T) {
	withGitHubStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/check-runs/555"):
			fmt.Fprint(w, `{"name":"build","html_url":"https://github.com/a/b/actions/runs/1/job/777"}`)
		case strings.Contains(r.URL.Path, "/actions/jobs/777/logs"):
			w.Header().Set("Content-Type", "text/plain")
			var b strings.Builder
			for i := 1; i <= 200; i++ {
				fmt.Fprintf(&b, "2026-11-30T21:50:21.2942587Z line %d\n", i)
			}
			fmt.Fprint(w, b.String())
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	r := NewRegistry()
	if err := registerGitHubActionsLogs(r); err != nil {
		t.Fatal(err)
	}
	res, err := r.InvokeJSON(context.Background(), "github_actions_logs", `{"repo":"a/b","check_id":555,"tail":10}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, "line 200") {
		t.Errorf("tail missing final line: %s", res)
	}
	if strings.Contains(res, "line 100") {
		t.Errorf("tail leaked earlier lines: %s", res[:400])
	}
	if !strings.Contains(res, `"truncated":true`) {
		t.Errorf("expected truncated flag: %s", res[:200])
	}
	if strings.Contains(res, "2026-11-30T") {
		t.Errorf("timestamps should be stripped: %s", res[:300])
	}
}
