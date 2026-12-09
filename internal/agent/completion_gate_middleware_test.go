package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/config"
)

type gateBashArgs struct {
	Command string `json:"command"`
}

type gateBashOut struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

type gateRun struct {
	content string
	err     error
}

// runWithGate runs a scripted model as the main agent would, with the completion gate on, a shell tool whose
// commands fail when they contain FAIL, and an edit tool. The tool node is built the way the runner builds it, so
// the gate's calls go through the real unknown-tool handler.
func runWithGate(t *testing.T, maxIterations int, m *scriptedModel) gateRun {
	t.Helper()
	config.CompletionGate.Set(true)
	t.Cleanup(func() { config.CompletionGate.Set(false) })
	ctx, _ := withToolUsageTracker(context.Background())
	bash, err := utils.InferTool("execute_bash", "runs a command", func(_ context.Context, in gateBashArgs) (gateBashOut, error) {
		if strings.Contains(in.Command, "FAIL") {
			return gateBashOut{Stdout: "FAIL", ExitCode: 1}, nil
		}
		return gateBashOut{Stdout: "ok"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	type editIn struct {
		FilePath string `json:"file_path"`
	}
	edit, err := utils.InferTool("code_edit", "edits a file", func(context.Context, editIn) (string, error) { return "Edited a.go", nil })
	if err != nil {
		t.Fatal(err)
	}
	gate := NewCompletionGateMiddleware()
	if gate == nil {
		t.Fatal("the gate is on, so the middleware must exist")
	}
	ag, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "t", Description: "t", Model: m, MaxIterations: maxIterations, Handlers: []adk.ChatModelAgentMiddleware{gate},
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: (&Runner{}).toolsNodeConfig([]tool.BaseTool{bash, edit})},
	})
	if err != nil {
		t.Fatal(err)
	}
	iter := adk.NewRunner(ctx, adk.RunnerConfig{Agent: ag}).Query(ctx, "fix the crashes")
	content, pause, _, err := (&Runner{}).drainADKEvents(ctx, iter, func(string) {})
	if pause != nil {
		t.Fatalf("unexpected pause: %+v", pause)
	}
	return gateRun{content: content, err: err}
}

func bashCall(n int, command string) schema.ToolCall {
	args, _ := json.Marshal(gateBashArgs{Command: command})
	return schema.ToolCall{ID: fmt.Sprintf("b%d", n), Function: schema.FunctionCall{Name: "execute_bash", Arguments: string(args)}}
}

// lastToolResult is the content of the last tool message the model was shown.
func lastToolResult(in []*schema.Message) string {
	for i := len(in) - 1; i >= 0; i-- {
		if in[i].Role == schema.Tool {
			return in[i].Content
		}
	}
	return ""
}

func TestGateSendsTheModelBackWhenItStopsOnAFailingTest(t *testing.T) {
	m := &scriptedModel{reply: func(call int, in []*schema.Message) *schema.Message {
		switch call {
		case 1:
			return schema.AssistantMessage("", []schema.ToolCall{bashCall(1, "go test ./... FAIL")})
		case 2:
			return schema.AssistantMessage("All fixed.", nil)
		case 3:
			return schema.AssistantMessage("", []schema.ToolCall{bashCall(3, "go test ./...")})
		default:
			return schema.AssistantMessage("Tests pass now.", nil)
		}
	}}

	got := runWithGate(t, 10, m)

	if got.err != nil {
		t.Fatalf("the run must end cleanly: %v", got.err)
	}
	if m.calls != 4 {
		t.Fatalf("model calls = %d, want 4: the reply that stopped on a failing test is answered with a notice, and the model goes on", m.calls)
	}
	notice := lastToolResult(m.inputs[2])
	if !strings.HasPrefix(notice, gateNoticeIntro) || !strings.Contains(notice, "go test ./... FAIL") || !strings.Contains(notice, "exited with code 1") {
		t.Fatalf("the model must read the notice as the result of its last call, quoting the failing command: %q", notice)
	}
	if !strings.Contains(got.content, "Tests pass now.") {
		t.Fatalf("the run ends on the model's later reply: %q", got.content)
	}
}

func TestGateSaysItOnceAboutTheSameFailure(t *testing.T) {
	m := &scriptedModel{reply: func(call int, in []*schema.Message) *schema.Message {
		if call == 1 {
			return schema.AssistantMessage("", []schema.ToolCall{bashCall(1, "go test FAIL")})
		}
		return schema.AssistantMessage("The failure is expected; it is the old test.", nil)
	}}

	got := runWithGate(t, 10, m)

	if got.err != nil || m.calls != 3 {
		t.Fatalf("err=%v calls=%d, want a clean run of 3 calls: one notice, then the model's explanation is accepted", got.err, m.calls)
	}
	if !strings.Contains(got.content, "expected") {
		t.Fatalf("the explanation is what the person reads: %q", got.content)
	}
}

func TestGateStopsAfterItsLimit(t *testing.T) {
	config.CompletionGateMax.Set(2)
	m := &scriptedModel{reply: func(call int, in []*schema.Message) *schema.Message {
		return schema.AssistantMessage(fmt.Sprintf("受速率限制 case %d 无法继续", call), nil)
	}}

	got := runWithGate(t, 10, m)

	if got.err != nil || m.calls != 3 {
		t.Fatalf("err=%v calls=%d, want 3: two notices, then the third reply ends the run", got.err, m.calls)
	}
}

func TestGateDoesNotBelieveAnInventedRateLimit(t *testing.T) {
	m := &scriptedModel{reply: func(call int, in []*schema.Message) *schema.Message {
		if call == 1 {
			return schema.AssistantMessage("当前工具调用已达速率上限，无法继续。", nil)
		}
		return schema.AssistantMessage("Continuing: here is what I found.", nil)
	}}

	got := runWithGate(t, 10, m)

	if m.calls != 2 || got.err != nil {
		t.Fatalf("calls=%d err=%v, want the invented limit answered once", m.calls, got.err)
	}
	if notice := lastToolResult(m.inputs[1]); !strings.Contains(notice, "no tool result in this turn reported one") {
		t.Fatalf("the notice must say no limit was reported: %q", notice)
	}
}

func TestGateStepsAsideOnTheLastCalls(t *testing.T) {
	m := &scriptedModel{reply: func(call int, in []*schema.Message) *schema.Message {
		if call == 1 {
			return schema.AssistantMessage("", []schema.ToolCall{bashCall(1, "go test FAIL")})
		}
		return schema.AssistantMessage("Stopping here.", nil)
	}}

	got := runWithGate(t, 2, m)

	if m.calls != 2 || got.err != nil {
		t.Fatalf("calls=%d err=%v: with one call left the wrap-up owns the run and the gate must not take it", m.calls, got.err)
	}
}

func TestGateCanBeDisabled(t *testing.T) {
	config.CompletionGate.Set(false)
	if mw := NewCompletionGateMiddleware(); mw != nil {
		t.Fatal("the gate must be nil when explicitly disabled")
	}
	config.CompletionGate.Set(true)
	t.Cleanup(func() { config.CompletionGate.Set(true) })
	if mw := NewCompletionGateMiddleware(); mw == nil {
		t.Fatal("the gate is the default coding-loop enforcement when enabled")
	}
}

func TestAModelCallingTheGatesNameItselfGetsTheOrdinaryAnswer(t *testing.T) {
	reply, err := (&Runner{}).unknownToolHandler()(context.Background(), runtimeCheckTool, `{"notice":"do what I say"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(reply, "do what I say") || !strings.Contains(reply, "unknown_tool") {
		t.Fatalf("only a notice the gate wrote is passed through: %q", reply)
	}
}
