package geminiweb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEndpointRejectsUntrustedAndUnsupportedRequests(t *testing.T) {
	s, _, browser := setupService(t)
	browser.fn = func(context.Context, string) (string, error) {
		t.Error("a rejected request reached the browser")
		return "", errors.New("should not generate")
	}
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	for _, tc := range []struct {
		name, method, path, body, key, host, origin string
		status                                      int
	}{
		{name: "missing key", method: "GET", path: "/models", status: 401},
		{name: "wrong key", method: "GET", path: "/models", key: "wrong", status: 401},
		{name: "DNS rebinding", method: "GET", path: "/models", key: s.state.Key, host: "attacker.example", status: 403},
		{name: "browser origin", method: "GET", path: "/models", key: s.state.Key, origin: "https://attacker.example", status: 403},
		{name: "models", method: "GET", path: "/models", key: s.state.Key, status: 200},
		{name: "wrong path", method: "POST", path: "/unknown", key: s.state.Key, status: 404},
		{name: "wrong method", method: "GET", path: "/chat/completions", key: s.state.Key, status: 405},
		{name: "invalid JSON", method: "POST", path: "/chat/completions", body: "{", key: s.state.Key, status: 400},
		{name: "missing model", method: "POST", path: "/chat/completions", body: `{"messages":[{"role":"user","content":"Hi"}]}`, key: s.state.Key, status: 400},
		{name: "images", method: "POST", path: "/chat/completions", body: `{"model":"gemini-web-default","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`, key: s.state.Key, status: 400},
		{name: "stateful Responses", method: "POST", path: "/responses", body: `{"model":"gemini-web-default","input":"Hi","previous_response_id":"resp_old"}`, key: s.state.Key, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(tc.method, s.base()+tc.path, strings.NewReader(tc.body))
			if tc.key != "" {
				req.Header.Set("Authorization", "Bearer "+tc.key)
			}
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tc.status, body)
			}
		})
	}
	s.maxPrompt = 1200
	large := testRequest()
	large.Messages[0].Content = jsonText(strings.Repeat("x", 1800))
	resp, _ := post(t, s, "/chat/completions", large)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatal("oversized transcript was not rejected")
	}
}

func TestStreamingChatAndResponsesTools(t *testing.T) {
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	browser.fn = func(_ context.Context, prompt string) (string, error) {
		return protocolReply(t, prompt, "", []any{map[string]any{
			"name": "read_file", "arguments": map[string]string{"path": "sample.txt"},
		}}), nil
	}
	chat := testRequest()
	chat.Stream = true
	resp, raw := post(t, s, "/chat/completions", chat)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(string(raw), `"finish_reason":"tool_calls"`) ||
		!strings.Contains(string(raw), "data: [DONE]") {
		t.Fatalf("invalid Chat SSE: %s", raw)
	}
	_, raw = post(t, s, "/responses", map[string]any{
		"model": defaultModel, "input": "Read sample.txt", "stream": true,
		"tools": []any{map[string]any{"type": "function", "name": "read_file", "parameters": map[string]any{"type": "object"}}},
	})
	events := []string{}
	var args, callID string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			t.Fatal(err)
		}
		if event["sequence_number"] != float64(len(events)) {
			t.Fatal("SSE event sequence is not monotonic")
		}
		kind, _ := event["type"].(string)
		events = append(events, kind)
		if kind == "response.output_item.added" {
			item := event["item"].(map[string]any)
			callID, _ = item["call_id"].(string)
			if item["name"] != "read_file" {
				t.Fatal("wrong tool name")
			}
		}
		if kind == "response.function_call_arguments.delta" {
			args += event["delta"].(string)
		}
	}
	if callID == "" || args != `{"path":"sample.txt"}` || len(events) < 5 || events[len(events)-1] != "response.completed" {
		t.Fatalf("invalid Responses tool stream: %s", raw)
	}
}

func TestDisableCancelsActiveGenerationAndStatusDoesNotBlock(t *testing.T) {
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	started, canceled := make(chan struct{}), make(chan struct{})
	browser.fn = func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return "", ctx.Err()
	}
	raw, _ := json.Marshal(testRequest())
	req, _ := http.NewRequest(http.MethodPost, s.base()+"/chat/completions", strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+s.state.Key)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("generation did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if status := s.call(ctx, "status", "{}"); status["busy"] != true {
		t.Fatal("status blocked or lost the busy state")
	}
	if r := s.call(ctx, "disable", "{}"); r["ok"] != true {
		t.Fatalf("disable did not cancel active generation: %v", r["error"])
	}
	select {
	case <-canceled:
	default:
		t.Fatal("active browser work was not canceled")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP request leaked after disabling")
	}
}
