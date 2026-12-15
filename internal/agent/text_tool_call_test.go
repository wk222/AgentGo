package agent

import (
	"context"
	"testing"
)

// The reply that ended the c5 run on qwen3.7-max, as the run's last message recorded it.
const observedTextToolCalls = "Let me look at the test files to understand what exactly is being tested:\n\n" +
	"[Tool call: code_view]\n" +
	`{"file_path":"E:\\gosdk\\tmp\\live\\runs\\r18\\ws\\lists\\arraylist\\arraylist_test.go","offset":190,"limit":30}` + "\n" +
	"[Tool call: code_view]\n" +
	`{"file_path":"E:\\gosdk\\tmp\\live\\runs\\r18\\ws\\queues\\priorityqueue\\priorityqueue_test.go","offset":75,"limit":90}` + "\n" +
	"[Tool call: code_view]\n" +
	`{"file_path":"E:\\gosdk\\tmp\\live\\runs\\r18\\ws\\trees\\binaryheap\\binaryheap_test.go","offset":0,"limit":200}`

func TestEndsWithTextToolCall(t *testing.T) {
	yes := []struct{ content, name string }{
		{observedTextToolCalls, "code_view"},
		{"[Tool call: execute_bash]\n{\"command\": \"go test ./...\"}", "execute_bash"},
		{"先看一下。\n\n[Tool call: code_view]\n{\n  \"file_path\": \"a.go\",\n  \"limit\": 20\n}\n", "code_view"},
		{"[tool call: code_view]\n{\"file_path\":\"a.go\"}", "code_view"},
		{"[Tool call:code_view] {\"file_path\":\"a.go\"}", "code_view"},
	}
	for _, c := range yes {
		name, ok := endsWithTextToolCall(c.content)
		if !ok || name != c.name {
			t.Errorf("want %q, got %q ok=%v for %q", c.name, name, ok, c.content)
		}
	}
	no := []string{
		"",
		"已修复，测试通过。",
		// the call is quoted in an explanation: words follow it
		"调用格式是 [Tool call: code_view]\n{\"file_path\":\"a.go\"}\n以上就是示例，你可以照着写。",
		// shown inside a code block
		"示例：\n```\n[Tool call: code_view]\n{\"file_path\":\"a.go\"}\n```",
		// the arguments were cut off, which is a truncated answer, not a call
		"[Tool call: code_view]\n{\"file_path\":\"a.go\",\"limit\":",
		// the header with nothing after it
		"[Tool call: code_view]",
		// arguments that are not an object
		"[Tool call: code_view]\n[1,2,3]",
		// not a tool name
		"[Tool call: ]\n{}",
	}
	for _, c := range no {
		if name, ok := endsWithTextToolCall(c); ok {
			t.Errorf("should not be a text tool call: %q (matched %q)", c, name)
		}
	}
}

func TestShouldTextToolCallNudgeGates(t *testing.T) {
	ctx := context.Background()
	res := func() *RunResult { return &RunResult{Content: observedTextToolCalls, UsedTools: true} }

	if name, ok := shouldTextToolCallNudge(ctx, res()); !ok || name != "code_view" {
		t.Fatalf("a tool-using run ending on a written call must be nudged, got %q ok=%v", name, ok)
	}
	if _, ok := shouldTextToolCallNudge(ctx, &RunResult{Content: observedTextToolCalls}); ok {
		t.Fatal("a reply from a run that never used a tool is not a half-finished job")
	}
	pending := res()
	pending.PendingApproval = &PendingApproval{}
	if _, ok := shouldTextToolCallNudge(ctx, pending); ok {
		t.Fatal("a run waiting for approval must not be nudged")
	}
	if _, ok := shouldTextToolCallNudge(context.WithValue(ctx, promiseNudgeCtxKey{}, struct{}{}), res()); ok {
		t.Fatal("the nudge's own continuation must not nudge again")
	}
	if _, ok := shouldTextToolCallNudge(ctx, nil); ok {
		t.Fatal("nil result")
	}
	t.Setenv("AGENTGO_PROMISE_NUDGE", "0")
	if _, ok := shouldTextToolCallNudge(ctx, res()); ok {
		t.Fatal("AGENTGO_PROMISE_NUDGE=0 must disable the nudge")
	}
}

// Which follow-up a finished turn gets: the written call is asked for properly, the promise is asked to be kept,
// an ordinary answer is left alone.
func TestWhatToNudge(t *testing.T) {
	ctx := context.Background()
	prompt, notice, ok := whatToNudge(ctx, &RunResult{Content: observedTextToolCalls, UsedTools: true})
	if !ok || prompt != textToolCallNudgePrompt("code_view") || notice == "" {
		t.Fatalf("written call: ok=%v prompt=%q", ok, prompt)
	}
	promise := "现在将结果写入 summary.txt。"
	prompt, _, ok = whatToNudge(ctx, &RunResult{Content: promise, UsedTools: true})
	if !ok || prompt != promiseNudgePrompt(promise) {
		t.Fatalf("promise: ok=%v prompt=%q", ok, prompt)
	}
	if _, _, ok = whatToNudge(ctx, &RunResult{Content: "已完成，三处都修好了。", UsedTools: true}); ok {
		t.Fatal("an ordinary answer must not be nudged")
	}
}
