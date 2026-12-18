package geminiweb

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func bigTools(n int) []tool {
	out := make([]tool, n)
	for i := range out {
		out[i] = tool{Type: "function", Function: function{
			Name:        fmt.Sprintf("tool_%d", i),
			Description: fmt.Sprintf("Does thing %d with the workspace. A second sentence that the index leaves out.", i),
			Parameters: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"A long description that makes the full schema heavy to send into a chat, repeated for weight."},` +
				`"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]}},"required":["path"]}`),
		}}
	}
	return out
}

func bigRequest(userText string) chatRequest {
	return chatRequest{Model: defaultModel, Tools: bigTools(40), Messages: []message{{Role: "user", Content: jsonText(userText)}}}
}

func TestCompactSignatureShowsRequiredThenOptionalParameters(t *testing.T) {
	got := compactSignature(json.RawMessage(`{"type":"object","properties":{
		"path":{"type":"string"},"mode":{"type":"string","enum":["r","w"]},"limit":{"type":["integer","null"]},
		"tags":{"type":"array","items":{"type":"string"}},"edits":{"type":"array","items":{"type":"object","required":["old","new"]}},
		"force":{"type":"boolean"}},"required":["path","edits"]}`))
	want := "(path, edits: {old,new}[], force?: bool, limit?: int, mode?: r|w, tags?: string[])"
	if got != want {
		t.Fatalf("signature\n got %s\nwant %s", got, want)
	}
	for _, empty := range []string{``, `{}`, `{"type":"object"}`, `not json`} {
		if s := compactSignature(json.RawMessage(empty)); s != "()" {
			t.Errorf("%q: %s", empty, s)
		}
	}
}

func TestSummaryKeepsTheFirstSentenceOnly(t *testing.T) {
	if got := summary("Read a file.  It must exist. Second.", 90); got != "Read a file." {
		t.Fatal(got)
	}
	if got := summary("读取文件。第二句话", 90); got != "读取文件。" {
		t.Fatal(got)
	}
	if got := summary(strings.Repeat("word ", 40), 30); len([]rune(got)) > 30 || !strings.HasSuffix(got, "…") {
		t.Fatalf("not cut: %q", got)
	}
}

func TestLargeToolSetIsListedAsSignaturesNotSchemas(t *testing.T) {
	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{func(p string) string { return protocolReply(t, p, "OK", []any{}) }}}
	sr.install(t, browser)
	req := bigRequest("hello")
	full, _ := json.Marshal(req.Tools)
	post(t, s, "/chat/completions", req)
	prompt := sr.prompts[0]
	if strings.Contains(prompt, `"properties"`) || !strings.Contains(prompt, "- tool_7(path, limit?: int, mode?: a|b) — Does thing 7 with the workspace.") {
		t.Fatalf("tools are not described by signatures:\n%s", prompt)
	}
	if !strings.Contains(prompt, "get_tool_schema") || len(prompt)*2 > len(full) {
		t.Fatalf("prompt is %d bytes against %d of schemas", len(prompt), len(full))
	}
}

func TestSmallOrForcedToolSetsKeepTheFullSchemas(t *testing.T) {
	small := testRequest()
	if useCompactTools(small) {
		t.Fatal("a small tool set needs no index")
	}
	forced := bigRequest("x")
	forced.ToolChoice = json.RawMessage(`"required"`)
	if useCompactTools(forced) {
		t.Fatal("a forced tool choice must be answered with a real call, so it keeps the schemas")
	}
	clash := bigRequest("x")
	clash.Tools = append(clash.Tools, tool{Type: "function", Function: function{Name: "tool_lookup"}})
	if useCompactTools(clash) {
		t.Fatal("a real tool named like a helper disables the helpers")
	}
	if !useCompactTools(bigRequest("x")) {
		t.Fatal("a large tool set is listed compactly")
	}
}

func TestHelperToolsAreAnsweredInTheChatWithoutTheHost(t *testing.T) {
	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{
		func(p string) string {
			return protocolReply(t, p, "", []any{map[string]any{"name": "tool_lookup", "arguments": map[string]string{"query": "thing 7"}}})
		},
		func(p string) string {
			return protocolReply(t, p, "", []any{map[string]any{"name": "get_tool_schema", "arguments": map[string]any{"names": []string{"tool_7", "nope"}}}})
		},
		func(p string) string {
			return protocolReply(t, p, "", []any{map[string]any{"name": "tool_7", "arguments": map[string]string{"path": "a.txt"}}})
		},
		func(p string) string { return protocolReply(t, p, "DONE", []any{}) },
	}}
	sr.install(t, browser)
	req := bigRequest("FIRST_USER_MARKER")
	resp, raw := post(t, s, "/chat/completions", req)
	m := chatMessage(t, raw)
	if resp.StatusCode != 200 || len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Name != "tool_7" || len(sr.prompts) != 3 {
		t.Fatalf("the host must see only the real call (%d browser calls): %s", len(sr.prompts), raw)
	}
	if !strings.Contains(sr.prompts[1], "Helper tool results") || !strings.Contains(sr.prompts[1], "tool_7(path") ||
		strings.Contains(sr.prompts[1], "tool_8(") {
		t.Fatalf("tool_lookup result:\n%s", sr.prompts[1])
	}
	if !strings.Contains(sr.prompts[2], `"properties"`) || !strings.Contains(sr.prompts[2], "Unknown tools: nope") ||
		strings.Contains(sr.prompts[2], "Does thing 8") {
		t.Fatalf("get_tool_schema result:\n%s", sr.prompts[2])
	}
	// The helper exchange is not part of the host's history: the next request is still a delta.
	req.Messages = append(req.Messages, m, message{Role: "tool", ToolCallID: m.ToolCalls[0].ID, Content: jsonText("RESULT")})
	_, raw = post(t, s, "/chat/completions", req)
	if !strings.Contains(string(raw), "DONE") || !strings.HasPrefix(sr.prompts[3], deltaMarker) {
		t.Fatalf("the chat did not continue:\n%s", sr.prompts[3])
	}
	if !strings.Contains(sr.prompts[3], "Helper tools tool_lookup") || strings.Contains(sr.prompts[3], `"properties"`) {
		t.Fatalf("a continued chat gets the reminder, not the index:\n%s", sr.prompts[3])
	}
}

func TestHelperMixedWithARealToolIsCorrected(t *testing.T) {
	s, browser := loginService(t)
	sr := &scriptedReplies{replies: []func(string) string{
		func(p string) string {
			return protocolReply(t, p, "", []any{
				map[string]any{"name": "get_tool_schema", "arguments": map[string]any{"names": []string{"tool_1"}}},
				map[string]any{"name": "tool_2", "arguments": map[string]string{"path": "a"}},
			})
		},
		func(p string) string {
			return protocolReply(t, p, "", []any{map[string]any{"name": "tool_2", "arguments": map[string]string{"path": "a"}}})
		},
	}}
	sr.install(t, browser)
	_, raw := post(t, s, "/chat/completions", bigRequest("x"))
	if len(chatMessage(t, raw).ToolCalls) != 1 || !strings.Contains(sr.prompts[1], "单独调用") {
		t.Fatalf("mixed helper call was not corrected (%d prompts): %s", len(sr.prompts), raw)
	}
}

func TestEndlessHelperQueriesStopAfterThreeRounds(t *testing.T) {
	s, browser := loginService(t)
	ask := func(p string) string {
		return protocolReply(t, p, "", []any{map[string]any{"name": "tool_lookup", "arguments": map[string]string{"query": ""}}})
	}
	sr := &scriptedReplies{replies: []func(string) string{ask, ask, ask, ask}}
	sr.install(t, browser)
	resp, _ := post(t, s, "/chat/completions", bigRequest("x"))
	if resp.StatusCode == 200 || len(sr.prompts) != 1+maxHelperRounds {
		t.Fatalf("status %d after %d browser calls", resp.StatusCode, len(sr.prompts))
	}
}

func TestToolCallKeysTheModelDriftsIntoAreAccepted(t *testing.T) {
	req := testRequest()
	for _, call := range []string{
		`{"tool":"read_file","args":{"path":"a"}}`,
		`{"name":"read_file","params":{"path":"a"}}`,
		`{"tool":"read_file","parameters":{"path":"a"}}`,
		`{"name":"read_file","arguments":"{\"path\":\"a\"}"}`,
	} {
		out, err := parseAnswer(`{"mate_response":"turn","tool_calls":[`+call+`]}`, req, "turn")
		if err != nil || len(out.ToolCalls) != 1 || out.ToolCalls[0].Function.Name != "read_file" || out.ToolCalls[0].Function.Arguments != `{"path":"a"}` {
			t.Errorf("%s: %+v %v", call, out, err)
		}
	}
	if _, err := parseAnswer(`{"tool_calls":[{"tool":"read_file","args":{"path":"a"}}]}`, req, "turn"); err == nil {
		t.Fatal("a reply without the turn marker was accepted")
	}
	if _, err := parseAnswer(`{"mate_response":"turn","tool_calls":[{"tool":"read_file"}]}`, req, "turn"); err == nil {
		t.Fatal("a call without arguments was accepted")
	}
}
