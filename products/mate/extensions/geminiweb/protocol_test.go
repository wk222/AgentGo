package geminiweb

import (
	"encoding/json"
	"strings"
	"testing"
)

func testRequest() chatRequest {
	return chatRequest{
		Model: defaultModel, Messages: []message{{Role: "user", Content: jsonText("read sample.txt")}},
		Tools: []tool{{Type: "function", Function: function{Name: "read_file", Parameters: json.RawMessage(`{"type":"object"}`)}}},
	}
}

func TestToolProtocolRejectsInvalidOutput(t *testing.T) {
	for _, tc := range []struct {
		name, output, choice string
		noParallel           bool
	}{
		{"plain text", "I cannot use tools", "", false},
		{"wrong turn", `{"mate_response":"old","tool_calls":[{"name":"read_file","arguments":{}}]}`, "", false},
		{"unknown tool", `{"mate_response":"turn","tool_calls":[{"name":"exec_shell","arguments":{}}]}`, "", false},
		{"array arguments", `{"mate_response":"turn","tool_calls":[{"name":"read_file","arguments":[]}]}`, "", false},
		{"null arguments", `{"mate_response":"turn","tool_calls":[{"name":"read_file","arguments":null}]}`, "", false},
		{"missing required", `{"mate_response":"turn","content":"No tools","tool_calls":[]}`, `"required"`, false},
		{"missing named", `{"mate_response":"turn","content":"No tools","tool_calls":[]}`, `{"type":"function","function":{"name":"read_file"}}`, false},
		{"parallel prohibited", `{"mate_response":"turn","tool_calls":[{"name":"read_file","arguments":{}},{"name":"read_file","arguments":{}}]}`, "", true},
		{"trailing output", `{"mate_response":"turn","content":"OK","tool_calls":[]} ignored`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := testRequest()
			req.ToolChoice = json.RawMessage(tc.choice)
			if tc.noParallel {
				no := false
				req.ParallelToolCalls = &no
			}
			if _, err := parseAnswer(tc.output, req, "turn"); err == nil {
				t.Fatal("unsafe or malformed tool response was accepted")
			}
		})
	}
}

func TestToolProtocolAcceptsCallsAndFinalAnswer(t *testing.T) {
	req := testRequest()
	out, err := parseAnswer("```json\n"+`{"mate_response":"turn","content":"","tool_calls":[{"name":"read_file","arguments":{"path":"sample.txt"}}]}`+"\n```", req, "turn")
	if err != nil || len(out.ToolCalls) != 1 {
		t.Fatalf("tool response: %v", err)
	}
	call := out.ToolCalls[0]
	if call.ID == "" || call.Type != "function" || call.Function.Name != "read_file" || call.Function.Arguments != `{"path":"sample.txt"}` {
		t.Fatalf("incorrect tool call: %+v", call)
	}
	out, err = parseAnswer(`{"mate_response":"turn","content":"Done","tool_calls":[]}`, req, "turn")
	if err != nil || out.Content != "Done" || len(out.ToolCalls) != 0 {
		t.Fatalf("final response: %+v %v", out, err)
	}
	out, err = parseAnswer(`{"mate_response":"turn","content":"","tool_calls":[{"name":"read_file","arguments":{"path":"C:\Users\wgk\Documents\GitHub\sample.txt"}}]}`, req, "turn")
	if err != nil || len(out.ToolCalls) != 1 {
		t.Fatalf("windows path response: %v", err)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(out.ToolCalls[0].Function.Arguments), &args); err != nil {
		t.Fatal(err)
	}
	if args["path"] != `C:\Users\wgk\Documents\GitHub\sample.txt` {
		t.Fatalf("windows path was altered: %q", args["path"])
	}
}

func TestPromptPreservesToolHistoryAndRejectsImages(t *testing.T) {
	req := testRequest()
	req.Messages = append(req.Messages,
		message{Role: "assistant", ToolCalls: []toolCall{{ID: "call_previous", Type: "function", Function: function{Name: "read_file", Arguments: `{"path":"sample.txt"}`}}}},
		message{Role: "tool", ToolCallID: "call_previous", Content: jsonText("FILE_CONTENT_123")},
	)
	prompt, err := buildPrompt(req, "turn")
	if err != nil || !strings.Contains(prompt, `"tool_call_id":"call_previous"`) || !strings.Contains(prompt, "FILE_CONTENT_123") {
		t.Fatalf("history lost: %v", err)
	}
	req.Messages[0].Content = json.RawMessage(`[{"type":"image_url","image_url":{"url":"https://example.com/image.png"}}]`)
	if _, err := buildPrompt(req, "turn"); err == nil {
		t.Fatal("image input was silently discarded")
	}
}

func TestResponsesReplayAndUnsupportedState(t *testing.T) {
	raw := []byte(`{"model":"gemini-web-default","instructions":"Be accurate","input":[
		{"role":"user","content":[{"type":"input_text","text":"Read the file"}]},
		{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"sample.txt\"}"},
		{"type":"function_call_output","call_id":"call_1","output":"file body"}
	],"tools":[{"type":"function","name":"read_file","parameters":{"type":"object"}}],
	"tool_choice":{"type":"function","name":"read_file"}}`)
	req, err := decodeResponses(raw)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := buildPrompt(req, "turn")
	if err != nil || len(req.Messages) != 4 || !strings.Contains(prompt, "file body") || !strings.Contains(prompt, "call_1") {
		t.Fatalf("replay failed: %v", err)
	}
	mode, name, err := req.choice()
	if err != nil || mode != "required" || name != "read_file" {
		t.Fatalf("named choice lost: %s %s %v", mode, name, err)
	}
	if _, err := decodeResponses([]byte(`{"previous_response_id":"resp_unknown","input":"continue"}`)); err == nil {
		t.Fatal("unsupported server-side history was accepted")
	}
}
