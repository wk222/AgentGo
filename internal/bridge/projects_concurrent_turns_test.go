package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"agentgo/internal/engine"
)

// fakeProjectModel is a local OpenAI-compatible model that drives one turn to a
// file write: it fetches the deferred write tool with tool_search, calls it
// once, and finishes. It is stateless: which file it asks for comes from the
// last user message and progress comes from the tool results in the
// conversation, so two turns running at once cannot be told apart by the server
// and each one still gets its own file name.
func fakeProjectModel(t *testing.T, toolName string) *httptest.Server {
	t.Helper()
	reminder := regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var in struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role       string `json:"role"`
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
				ToolCalls  []struct {
					ID string `json:"id"`
				} `json:"tool_calls"`
			} `json:"messages"`
			Tools []struct {
				Function struct{ Name string } `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		// Progress comes from the tool call ids this model handed out, so a
		// resumed turn (which may not repeat the user's words) is still known.
		marker, searched, wrote := "", false, false
		note := func(id string) {
			switch {
			case strings.HasPrefix(id, "call-search-"):
				searched = true
				if marker == "" {
					marker = strings.TrimPrefix(id, "call-search-")
				}
			case strings.HasPrefix(id, "call-write-"):
				wrote = true
				if marker == "" {
					marker = strings.TrimPrefix(id, "call-write-")
				}
			}
		}
		for _, m := range in.Messages {
			if m.ToolCallID != "" {
				note(m.ToolCallID)
			}
			for _, tc := range m.ToolCalls {
				note(tc.ID)
			}
		}
		for _, m := range in.Messages {
			if m.Role != "user" {
				continue
			}
			if text := strings.TrimSpace(reminder.ReplaceAllString(m.Content, "")); text != "" {
				marker = text
			}
		}
		var offered []string
		for _, cand := range in.Tools {
			offered = append(offered, cand.Function.Name)
		}
		if marker == "" {
			t.Errorf("no user message in %+v", in.Messages)
			http.Error(w, "no user message", http.StatusBadRequest)
			return
		}

		var delta map[string]any
		finish := "stop"
		switch {
		case wrote:
			delta = map[string]any{"role": "assistant", "content": "done " + marker}
		case !searched:
			if !slices.Contains(offered, "tool_search") {
				t.Errorf("tool_search was not offered; offered=%v", offered)
				http.Error(w, "tool_search not offered", http.StatusBadRequest)
				return
			}
			args, _ := json.Marshal(map[string]string{"query": "select:" + toolName})
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": "call-search-" + marker, "type": "function",
				"function": map[string]string{"name": "tool_search", "arguments": string(args)},
			}}}
			finish = "tool_calls"
		default:
			args, _ := json.Marshal(map[string]string{
				"path":    fmt.Sprintf("note-%s.txt", marker),
				"content": marker,
			})
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": "call-write-" + marker, "type": "function",
				"function": map[string]string{"name": toolName, "arguments": string(args)},
			}}}
			finish = "tool_calls"
		}

		if !in.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "fake", "object": "chat.completion", "created": 1, "model": "fake",
				"choices": []any{map[string]any{
					"index": 0, "message": delta, "finish_reason": finish,
				}},
				"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
			})
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		chunk := func(d map[string]any, reason any) {
			payload, _ := json.Marshal(map[string]any{
				"id": "fake", "object": "chat.completion.chunk", "created": 1, "model": "fake",
				"choices": []any{map[string]any{"index": 0, "delta": d, "finish_reason": reason}},
			})
			fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		chunk(delta, nil)
		chunk(map[string]any{}, finish)
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
}

// Two complete turns, two projects, one runner, at the same time. Each turn asks
// the model for a file of its own; each file must land in the project the turn
// was scoped to, and nothing may land in the active workspace.
func TestTwoConcurrentTurnsWriteIntoTheirOwnProjects(t *testing.T) {
	const toolName = "create_workspace_file"
	srv := fakeProjectModel(t, toolName)
	defer srv.Close()

	rt := boot(t)
	if err := rt.SetLLMConfig(LLMConfig{APIBase: srv.URL, APIKey: "test", Model: "fake"}); err != nil {
		t.Fatalf("set llm config: %v", err)
	}
	// Writing a file asks for approval in balanced mode; open mode lets both
	// turns finish without a person in between.
	if err := rt.SetGovernanceControlMode("open"); err != nil {
		t.Fatalf("set control mode: %v", err)
	}

	svc := &AppService{rt: rt}
	type side struct {
		marker string
		root   string
		id     string
	}
	sides := []side{{marker: "A", root: t.TempDir()}, {marker: "B", root: t.TempDir()}}
	for i := range sides {
		s := &sides[i]
		if _, err := rt.projects.EnsureForRoot(context.Background(), s.root, ""); err != nil {
			t.Fatalf("register project %s: %v", s.marker, err)
		}
		res := svc.NewSession("会话" + s.marker)
		id, _ := res["id"].(string)
		if id == "" {
			t.Fatalf("NewSession %s = %+v", s.marker, res)
		}
		if err := rt.Sessions().SetProject(context.Background(), id, "proj-"+s.marker, s.root); err != nil {
			t.Fatalf("bind session %s: %v", s.marker, err)
		}
		s.id = id
	}

	type outcome struct {
		marker string
		res    engine.RunResult
	}
	results := make(chan outcome, len(sides))
	var wg sync.WaitGroup
	for _, s := range sides {
		wg.Add(1)
		go func(s side) {
			defer wg.Done()
			// Workspace names the conversation's own project: the resolver checks
			// it against the binding before the run is scoped to it.
			results <- outcome{s.marker, rt.runEngineTurn(context.Background(), engine.RunRequest{
				Engine: EinoEngineID, SessionID: s.id, Input: s.marker, Workspace: s.root,
			}, nil)}
		}(s)
	}
	wg.Wait()
	close(results)

	for o := range results {
		if o.res.Error != "" {
			t.Fatalf("turn %s failed: %s", o.marker, o.res.Error)
		}
	}

	active := rt.WorkspaceRoot()
	for _, s := range sides {
		want := filepath.Join(s.root, "note-"+s.marker+".txt")
		body, err := os.ReadFile(want)
		if err != nil {
			t.Fatalf("turn %s did not write %s: %v", s.marker, want, err)
		}
		if strings.TrimSpace(string(body)) != s.marker {
			t.Fatalf("%s contains %q, want %q", want, body, s.marker)
		}
		for _, other := range sides {
			if other.marker == s.marker {
				continue
			}
			if _, err := os.Stat(filepath.Join(s.root, "note-"+other.marker+".txt")); err == nil {
				t.Fatalf("project %s got the file of project %s", s.marker, other.marker)
			}
		}
		if _, err := os.Stat(filepath.Join(active, "note-"+s.marker+".txt")); err == nil {
			t.Fatalf("turn %s wrote into the active workspace %s", s.marker, active)
		}
	}
}

// The approval path is where a run stops and is picked up again later. Both
// turns pause on the write, both are approved at the same time, and each
// resumed run must still be the one that belongs to its project.
func TestTwoPausedApprovalsResumeIntoTheirOwnProjects(t *testing.T) {
	const toolName = "create_workspace_file"
	srv := fakeProjectModel(t, toolName)
	defer srv.Close()

	rt := boot(t)
	if err := rt.SetLLMConfig(LLMConfig{APIBase: srv.URL, APIKey: "test", Model: "fake"}); err != nil {
		t.Fatalf("set llm config: %v", err)
	}
	// Balanced asks before a file is written, which is what pauses the turns.
	if err := rt.SetGovernanceControlMode("balanced"); err != nil {
		t.Fatalf("set control mode: %v", err)
	}

	svc := &AppService{rt: rt}
	type side struct {
		marker     string
		root       string
		id         string
		approvalID string
	}
	sides := []side{{marker: "A", root: t.TempDir()}, {marker: "B", root: t.TempDir()}}
	for i := range sides {
		s := &sides[i]
		if _, err := rt.projects.EnsureForRoot(context.Background(), s.root, ""); err != nil {
			t.Fatalf("register project %s: %v", s.marker, err)
		}
		res := svc.NewSession("会话" + s.marker)
		id, _ := res["id"].(string)
		if id == "" {
			t.Fatalf("NewSession %s = %+v", s.marker, res)
		}
		if err := rt.Sessions().SetProject(context.Background(), id, "proj-"+s.marker, s.root); err != nil {
			t.Fatalf("bind session %s: %v", s.marker, err)
		}
		s.id = id
	}

	type outcome struct {
		marker string
		res    engine.RunResult
	}
	results := make(chan outcome, len(sides))
	var wg sync.WaitGroup
	for _, s := range sides {
		wg.Add(1)
		go func(s side) {
			defer wg.Done()
			results <- outcome{s.marker, rt.runEngineTurn(context.Background(), engine.RunRequest{
				Engine: EinoEngineID, SessionID: s.id, Input: s.marker, Workspace: s.root,
			}, nil)}
		}(s)
	}
	wg.Wait()
	close(results)

	for o := range results {
		if o.res.Error != "" {
			t.Fatalf("turn %s failed before the approval: %s", o.marker, o.res.Error)
		}
		if !o.res.Pending {
			t.Fatalf("turn %s did not stop for an approval: %+v", o.marker, o.res)
		}
		for i := range sides {
			if sides[i].marker != o.marker {
				continue
			}
			for _, m := range o.res.Messages {
				if m.ApprovalID != "" {
					sides[i].approvalID = m.ApprovalID
				}
			}
			if sides[i].approvalID == "" {
				t.Fatalf("turn %s stopped without an approval id: %+v", o.marker, o.res.Messages)
			}
		}
	}

	// Approve both at once: the resumed runs overlap, and each must stay in its
	// own project even though neither goes through the turn boundary again.
	var resumed sync.WaitGroup
	for _, s := range sides {
		resumed.Add(1)
		go func(s side) {
			defer resumed.Done()
			if out := svc.ResolveApproval(s.approvalID, true, "", ""); out["success"] != true {
				t.Errorf("resolve approval %s = %+v", s.marker, out)
			}
		}(s)
	}
	resumed.Wait()

	active := rt.WorkspaceRoot()
	for _, s := range sides {
		want := filepath.Join(s.root, "note-"+s.marker+".txt")
		body, err := os.ReadFile(want)
		if err != nil {
			t.Fatalf("resumed turn %s did not write %s: %v", s.marker, want, err)
		}
		if strings.TrimSpace(string(body)) != s.marker {
			t.Fatalf("%s contains %q, want %q", want, body, s.marker)
		}
		for _, other := range sides {
			if other.marker == s.marker {
				continue
			}
			if _, err := os.Stat(filepath.Join(s.root, "note-"+other.marker+".txt")); err == nil {
				t.Fatalf("project %s got the file of project %s", s.marker, other.marker)
			}
		}
		if _, err := os.Stat(filepath.Join(active, "note-"+s.marker+".txt")); err == nil {
			t.Fatalf("resumed turn %s wrote into the active workspace %s", s.marker, active)
		}
	}
}
