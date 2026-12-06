package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func httpDo(t *testing.T, srv *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func waitStatus(t *testing.T, srv *httptest.Server, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, v := httpDo(t, srv, "GET", "/api/runs/"+id, nil)
		if v["status"] == want {
			return v
		}
		time.Sleep(50 * time.Millisecond)
	}
	_, v := httpDo(t, srv, "GET", "/api/runs/"+id, nil)
	t.Fatalf("run %s never reached %s; last: %v", id, want, v)
	return nil
}

// The review UI's API end to end: submit, wait for the pause, refuse an anonymous answer, accept a named one,
// and keep the media route from reading outside the studio folder.
func TestHTTPReviewFlow(t *testing.T) {
	clip := makeTestClip(t)
	c := testCfg(t)
	tk := newTicket(t)
	tk.DurationS = 3
	tk.ExpectDogs = 1
	h, err := OpenHost(Deps{Cfg: c, Provider: &fakeProvider{clip: clip}, Vision: fakeVision{reply: passReply}, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(NewServer(ctx, h).Handler())
	defer srv.Close()

	if code, out := httpDo(t, srv, "POST", "/api/runs", map[string]any{"run_id": "../evil", "ticket": tk}); code != 400 {
		t.Fatalf("a run id with path characters must be refused, got %d %v", code, out)
	}
	if code, out := httpDo(t, srv, "POST", "/api/runs", map[string]any{"run_id": "r1", "ticket": tk}); code != 202 {
		t.Fatalf("submit: %d %v", code, out)
	}
	v := waitStatus(t, srv, "r1", "paused")
	if v["clip_url"] == nil || v["sheet_url"] == nil {
		t.Fatalf("a paused run must expose the clip and the contact sheet: %v", v)
	}
	for _, key := range []string{"clip_url", "sheet_url"} {
		resp, err := http.Get(srv.URL + v[key].(string))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s did not load: %v %v", key, resp, err)
		}
		resp.Body.Close()
	}

	if code, _ := httpDo(t, srv, "POST", "/api/runs/r1/answer", map[string]any{"decision": "approve"}); code != 400 {
		t.Fatalf("an answer without a name must be refused, got %d", code)
	}
	if code, _ := httpDo(t, srv, "POST", "/api/runs/r1/answer", map[string]any{"decision": "maybe", "by": "wgk"}); code != 400 {
		t.Fatalf("an unclear decision must be refused, got %d", code)
	}
	if code, out := httpDo(t, srv, "POST", "/api/runs/r1/answer", map[string]any{"decision": "approve", "by": "wgk"}); code != 200 || out["status"] != "completed" {
		t.Fatalf("approve: %d %v", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(c.projectDir(tk.Project), "approvals.jsonl"))
	if !strings.Contains(string(b), `"by":"wgk"`) {
		t.Fatalf("the approval must carry the name: %s", b)
	}
	if code, _ := httpDo(t, srv, "POST", "/api/runs/r1/answer", map[string]any{"decision": "approve", "by": "wgk"}); code != 409 {
		t.Fatalf("answering a finished run must conflict, got %d", code)
	}

	outside := filepath.Join(t.TempDir(), "secret.jpg")
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	if code, _ := httpDo(t, srv, "GET", "/media?path="+outside, nil); code != 403 {
		t.Fatalf("a file outside the studio folder must not be served, got %d", code)
	}
	if code, _ := httpDo(t, srv, "GET", "/media?path="+filepath.Join(c.Root, "workflow.db"), nil); code != 403 {
		t.Fatalf("only video and image files may be served, got %d", code)
	}
}

// A run left "running" by a dead process must not stay running for ever, and retrying it must not pay again.
func TestStaleRunsAreMarkedAndRetryDoesNotResubmit(t *testing.T) {
	clip := makeTestClip(t)
	c := testCfg(t)
	tk := newTicket(t)
	tk.DurationS = 3
	tk.ExpectDogs = 1
	p := &fakeProvider{clip: clip}
	h, err := OpenHost(Deps{Cfg: c, Provider: p, Vision: fakeVision{reply: passReply}, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := h.Run(context.Background(), "r1", toJSON(tk)); err != nil {
		t.Fatal(err)
	}
	// pretend the process died while the run was in flight
	s, _ := h.LoadRun("r1")
	s.Status = "running"
	h.save(&s)
	if n := h.MarkStale(); n != 1 {
		t.Fatalf("stale runs marked = %d", n)
	}
	if s, _ = h.LoadRun("r1"); s.Status != "interrupted" {
		t.Fatalf("status = %s", s.Status)
	}
	if s, err = h.Execute(context.Background(), "r1"); err != nil || s.Status != "paused" {
		t.Fatalf("retry: %v %+v", err, s)
	}
	if p.submits.Load() != 1 {
		t.Fatalf("retry must reuse the finished clip, submits = %d", p.submits.Load())
	}
}
