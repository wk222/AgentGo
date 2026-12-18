package geminiweb

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const deltaMarker = "Continue this AgentGo conversation in the same chat"

func loginService(t *testing.T) (*Service, *testBrowser) {
	t.Helper()
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	return s, browser
}

type scriptedReplies struct {
	prompts []string
	replies []func(prompt string) string
}

func (sr *scriptedReplies) install(t *testing.T, b *testBrowser) {
	b.fn = func(_ context.Context, prompt string) (string, error) {
		sr.prompts = append(sr.prompts, prompt)
		i := len(sr.prompts) - 1
		if i >= len(sr.replies) {
			t.Fatalf("unexpected browser call %d", i+1)
		}
		return sr.replies[i](prompt), nil
	}
}

func chatMessage(t *testing.T, raw []byte) message {
	t.Helper()
	var out struct {
		Choices []struct {
			Message message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("decode completion: %s", raw)
	}
	return out.Choices[0].Message
}

// The Responses API replays one turn as separate items (text, then each tool
// call); they must still be recognised as the turn the extension answered with.
func TestResponsesReplayContinuesTheSameChat(t *testing.T) {
	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{
		func(p string) string {
			return protocolReply(t, p, "NOTE_BEFORE_CALLS", []any{
				map[string]any{"name": "read_file", "arguments": map[string]string{"path": "a.txt"}},
				map[string]any{"name": "read_file", "arguments": map[string]string{"path": "b.txt"}},
			})
		},
		func(p string) string { return protocolReply(t, p, "ALL_READ", []any{}) },
	}}
	sr.install(t, browser)
	tools := []any{map[string]any{"type": "function", "name": "read_file", "parameters": map[string]any{"type": "object"}}}
	user := map[string]any{"role": "user", "content": "FIRST_USER_MARKER"}
	_, raw := post(t, s, "/responses", map[string]any{"model": defaultModel, "input": []any{user}, "tools": tools})
	var first struct {
		Output []map[string]any `json:"output"`
	}
	if err := json.Unmarshal(raw, &first); err != nil || len(first.Output) != 3 {
		t.Fatalf("first response: %s", raw)
	}
	// A client replays the response's output items, then the results of its calls.
	input := []any{user}
	var results []any
	for _, item := range first.Output {
		input = append(input, item)
		if item["type"] == "function_call" {
			results = append(results, map[string]any{"type": "function_call_output", "call_id": item["call_id"], "output": "BODY_" + item["call_id"].(string)})
		}
	}
	input = append(input, results...)
	input = append(input, map[string]any{"role": "user", "content": "SECOND_USER_MARKER"})
	_, raw = post(t, s, "/responses", map[string]any{"model": defaultModel, "input": input, "tools": tools})
	if !strings.Contains(string(raw), "ALL_READ") {
		t.Fatalf("second response: %s", raw)
	}
	second := sr.prompts[1]
	if !strings.HasPrefix(second, deltaMarker) || strings.Contains(second, "FIRST_USER_MARKER") || !strings.Contains(second, "SECOND_USER_MARKER") {
		t.Fatalf("the replayed turn did not continue the chat:\n%s", second)
	}
	if strings.Count(second, `"role":"tool"`) != 2 {
		t.Fatalf("both tool results belong in the delta:\n%s", second)
	}
}

// Clients re-serialize the assistant turn: surrounding whitespace, pretty
// printed arguments. That is still the same turn.
func TestReserializedAssistantTurnStillContinuesTheChat(t *testing.T) {
	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{
		func(p string) string {
			return protocolReply(t, p, "", []any{map[string]any{"name": "read_file", "arguments": map[string]string{"path": "sample.txt", "mode": "text"}}})
		},
		func(p string) string { return protocolReply(t, p, "DONE", []any{}) },
	}}
	sr.install(t, browser)
	req := testRequest()
	req.Messages = []message{{Role: "user", Content: jsonText("FIRST_USER_MARKER")}}
	_, raw := post(t, s, "/chat/completions", req)
	m := chatMessage(t, raw)
	if len(m.ToolCalls) != 1 {
		t.Fatalf("no tool call: %s", raw)
	}
	m.Content = jsonText("  \n")
	m.ToolCalls[0].Function.Arguments = "{ \"path\" :  \"sample.txt\", \"mode\": \"text\" }" // keys in another order
	req.Messages = append(req.Messages, m, message{Role: "tool", ToolCallID: m.ToolCalls[0].ID, Content: jsonText("RESULT")})
	_, raw = post(t, s, "/chat/completions", req)
	if !strings.Contains(string(raw), "DONE") || !strings.HasPrefix(sr.prompts[1], deltaMarker) {
		t.Fatalf("a re-serialized turn started a new chat:\n%s", sr.prompts[1])
	}
}

func TestUnchangedToolsAreNotSentAgainButChangedToolsAre(t *testing.T) {
	s, browser := loginService(t)
	final := func(p string) string { return protocolReply(t, p, "OK", []any{}) }
	sr := &scriptedReplies{replies: []func(string) string{final, final, final}}
	sr.install(t, browser)
	req := testRequest()
	req.Messages = []message{{Role: "user", Content: jsonText("one")}}
	extend := func(raw []byte, next string) {
		req.Messages = append(req.Messages, chatMessage(t, raw), message{Role: "user", Content: jsonText(next)})
	}
	_, raw := post(t, s, "/chat/completions", req)
	extend(raw, "two")
	_, raw = post(t, s, "/chat/completions", req)
	extend(raw, "three")
	req.Tools = append(req.Tools, tool{Type: "function", Function: function{Name: "write_file", Parameters: json.RawMessage(`{"type":"object"}`)}})
	post(t, s, "/chat/completions", req)

	if !strings.Contains(sr.prompts[0], `"parameters"`) {
		t.Fatal("the first prompt must carry the tool schemas")
	}
	if strings.Contains(sr.prompts[1], `"parameters"`) || !strings.Contains(sr.prompts[1], "unchanged") || !strings.Contains(sr.prompts[1], "read_file") {
		t.Fatalf("an unchanged tool set was sent again:\n%s", sr.prompts[1])
	}
	if !strings.Contains(sr.prompts[2], `"parameters"`) || !strings.Contains(sr.prompts[2], "write_file") || strings.Contains(sr.prompts[2], "unchanged") {
		t.Fatalf("a changed tool set must be sent in full:\n%s", sr.prompts[2])
	}
	if !strings.HasPrefix(sr.prompts[2], deltaMarker) {
		t.Fatal("changing the tools should not start a new chat")
	}
}

func TestUnknownToolIsCorrectedInPlaceUpToTwice(t *testing.T) {
	unknown := func(p string) string {
		return protocolReply(t, p, "", []any{map[string]any{"name": "exec_shell", "arguments": map[string]string{}}})
	}
	valid := func(p string) string { return protocolReply(t, p, "FIXED", []any{}) }

	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{unknown, unknown, valid}}
	sr.install(t, browser)
	resp, raw := post(t, s, "/chat/completions", testRequest())
	if resp.StatusCode != 200 || !strings.Contains(string(raw), "FIXED") || len(sr.prompts) != 3 {
		t.Fatalf("two corrections should be enough (%d prompts): %s", len(sr.prompts), raw)
	}
	if !strings.Contains(sr.prompts[1], `"exec_shell"`) || !strings.Contains(sr.prompts[1], "read_file") {
		t.Fatalf("the correction must name the bad tool and the real ones:\n%s", sr.prompts[1])
	}

	s, browser = loginService(t)
	sr = &scriptedReplies{replies: []func(string) string{unknown, unknown, unknown}}
	sr.install(t, browser)
	resp, raw = post(t, s, "/chat/completions", testRequest())
	if resp.StatusCode == 200 || len(sr.prompts) != 3 {
		t.Fatalf("a model that never complies must fail after 2 corrections (%d prompts): %s", len(sr.prompts), raw)
	}
}

func TestSideRequestDoesNotEvictTheWorkingChatTab(t *testing.T) {
	b := &browser{}
	base := time.Now()
	for i := 0; i < maxConversationTabs; i++ {
		b.bindTab(string(rune('a'+i)), convTab{target: "t" + string(rune('a'+i)), lastUsed: base.Add(time.Duration(i) * time.Second)})
	}
	// "a" is the oldest but is generating right now.
	b.markBusy("a")
	evicted := b.bindTab("new", convTab{target: "tnew", lastUsed: base.Add(time.Minute)})
	if len(evicted) != 1 || evicted[0].target != "tb" {
		t.Fatalf("the oldest idle tab goes, not the busy one: %+v", evicted)
	}
	if _, ok := b.convs["a"]; !ok || len(b.convs) != maxConversationTabs {
		t.Fatalf("busy tab lost or tab limit exceeded: %d tabs", len(b.convs))
	}
}
