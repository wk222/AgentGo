package agent

import (
	"context"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

// callsOnceModel calls the named tool on its first turn and answers in words once a tool result is in.
type callsOnceModel struct{ name string }

func (m callsOnceModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, msg := range messages {
		if msg.Role == schema.Tool {
			return schema.AssistantMessage("carried on", nil), nil
		}
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "u1", Type: "function", Function: schema.FunctionCall{Name: m.name, Arguments: "{}"}}}), nil
}

func (m callsOnceModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m callsOnceModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

// registryTool is a tool that counts how often it ran.
func registryTool(t *testing.T, name string, ran *atomic.Int32) tool.BaseTool {
	t.Helper()
	tl, err := utils.InferTool(name, "test tool", func(_ context.Context, _ struct{}) (string, error) {
		ran.Add(1)
		return "ran " + name, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

// callOutcome is how a run that called one tool went.
type callOutcome struct {
	told        []string // what the model was told, tool result by tool result
	final       string   // what it said in the end
	interrupted bool     // the run stopped to ask the user
	err         error    // the run ended with an error
}

// runCalling runs the whole real agent (the real middleware chain, the real tool node) with a model that
// calls name once. afterBuild, if set, runs once the agent is assembled and before it starts: what it does to
// the registry is what happens to the registry in the middle of a run.
func runCalling(t *testing.T, r *Runner, sm SessionMode, nodeTools []tool.BaseTool, name string, afterBuild func()) callOutcome {
	t.Helper()
	ctx := WithSessionMode(context.Background(), sm)
	ctx = BindRunContext(ctx, "unknown-tool")
	m := callsOnceModel{name: name}
	handlers, err := r.BuildADKHandlers(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	a, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "unknown-tool", Description: "test", Model: m, Handlers: handlers, MaxIterations: 4,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: r.toolsNodeConfig(nodeTools)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if afterBuild != nil {
		afterBuild()
	}
	var out callOutcome
	it := adk.NewRunner(ctx, adk.RunnerConfig{Agent: a}).Run(ctx, []adk.Message{schema.UserMessage("go")})
	for {
		ev, ok := it.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			out.err = ev.Err
			break
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			out.interrupted = true
			break
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		mv := ev.Output.MessageOutput
		switch {
		case mv.Role == schema.Tool || (mv.Message != nil && mv.Message.Role == schema.Tool):
			out.told = append(out.told, toolMessageText(mv))
		case mv.Message != nil && len(mv.Message.ToolCalls) == 0:
			out.final = mv.Message.Content
		}
	}
	return out
}

// runCallingTool is runCalling for a run that is expected to go all the way through.
func runCallingTool(t *testing.T, r *Runner, sm SessionMode, nodeTools []tool.BaseTool, name string, afterBuild func()) (told []string, final string) {
	t.Helper()
	out := runCalling(t, r, sm, nodeTools, name, afterBuild)
	if out.err != nil {
		t.Fatalf("the run ended with an error instead of carrying on: %v", out.err)
	}
	if out.interrupted {
		t.Fatal("the run stopped to ask for approval")
	}
	return out.told, out.final
}

// A call to a tool that is not there is answered with a tool result and the run goes on. It used to end the
// turn with "tool todo not found in toolsNode indexes".
func TestAnUnknownToolIsAnAnswerNotTheEndOfTheRun(t *testing.T) {
	// The default assistant mode is the one users are in; admin is the one with no allowlist at all.
	for name, sm := range map[string]SessionMode{
		"assistant": {Profile: ModeAssistant},
		"admin":     {Profile: ModeAdmin, Canvas: CanvasDeep},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPipelineTestRunner(t)
			r.toolReg = tools.NewRegistry()
			var ran atomic.Int32
			r.toolReg.AddTool(registryTool(t, "manage_todo", &ran))
			r.toolReg.AddTool(registryTool(t, "read_file", &ran))

			// The node needs a tool of its own to exist at all; the one the model asks for is not among them.
			told, final := runCallingTool(t, r, sm, []tool.BaseTool{registryTool(t, "placeholder_tool", &ran)}, "todo", nil)

			if final != "carried on" {
				t.Fatalf("final answer %q: the model never got to continue", final)
			}
			if len(told) != 1 || !strings.Contains(told[0], `no tool named \"todo\"`) {
				t.Fatalf("the model was told %q, want it to learn there is no tool todo", told)
			}
			if !strings.Contains(told[0], "manage_todo") || strings.Contains(told[0], "read_file") {
				t.Errorf("the closest tools should be offered, and only those: %q", told[0])
			}
			if ran.Load() != 0 {
				t.Errorf("a tool ran for a call that named none of them: %d", ran.Load())
			}
		})
	}
}

// A tool registered after the agent was assembled (the model made it a moment ago with create_tool) is simply
// run. The node was built without it, and used to answer "tool late_tool not found in toolsNode indexes".
func TestAToolRegisteredAfterTheNodeWasBuiltIsRun(t *testing.T) {
	r := newPipelineTestRunner(t)
	r.toolReg = tools.NewRegistry()
	var ran atomic.Int32
	nodeTools := []tool.BaseTool{registryTool(t, "early_tool", &ran)}
	r.toolReg.AddTool(nodeTools[0])

	told, final := runCallingTool(t, r, SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}, nodeTools, "late_tool", func() {
		r.toolReg.AddTool(registryTool(t, "late_tool", &ran))
	})
	if final != "carried on" || len(told) != 1 || !strings.Contains(told[0], "ran late_tool") {
		t.Fatalf("final %q, told %q: the late tool should have run and its result been returned", final, told)
	}
	if ran.Load() != 1 {
		t.Errorf("the late tool ran %d times, want 1", ran.Load())
	}
}

// Running a tool late does not get it out of governance: the call passes the same middleware, by its name,
// as a call to a tool the node was built with. start_process_app always asks the user first.
func TestALateToolStillAsksForApprovalByItsName(t *testing.T) {
	r := newPipelineTestRunner(t)
	r.toolReg = tools.NewRegistry()
	var ran atomic.Int32
	nodeTools := []tool.BaseTool{registryTool(t, "early_tool", &ran)}
	r.toolReg.AddTool(nodeTools[0])

	out := runCalling(t, r, SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}, nodeTools, "start_process_app", func() {
		r.toolReg.AddTool(registryTool(t, "start_process_app", &ran))
	})

	pending, err := r.queue.ListPending(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ran.Load() != 0 {
		t.Fatalf("start_process_app ran %d times without anyone being asked (outcome %+v)", ran.Load(), out)
	}
	if len(pending) != 1 {
		t.Fatalf("%d approval requests are waiting, want 1 (outcome %+v)", len(pending), out)
	}
}

// The mode decides which late tools run, the way it decides which tools the node is built with. The read-only
// canvas does not get a way to call a tool that writes just because the tool appeared in the middle of a run.
func TestTheModeDecidesWhichLateToolsRun(t *testing.T) {
	r := newPipelineTestRunner(t)
	r.toolReg = tools.NewRegistry()
	var ran atomic.Int32
	// An allowed static tool has to exist, or the registry falls back to offering everything it has.
	r.toolReg.AddTool(registryTool(t, "list_workspace_dir", &ran))
	r.toolReg.AddTool(registryTool(t, "write_everything_tool", &ran))
	r.toolReg.AddTool(registryTool(t, "lookup_thing", &ran))

	ctx := WithSessionMode(context.Background(), SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused})

	reply, err := r.unknownToolHandler()(ctx, "write_everything_tool", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if ran.Load() != 0 || !strings.Contains(reply, "unknown_tool") {
		t.Fatalf("ran=%d reply=%s: the read-only canvas must not run a tool that writes", ran.Load(), reply)
	}

	reply, err = r.unknownToolHandler()(ctx, "lookup_thing", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if ran.Load() != 1 || !strings.Contains(reply, "ran lookup_thing") {
		t.Fatalf("ran=%d reply=%s: the same canvas does run a tool that only reads", ran.Load(), reply)
	}
}

func TestNearestToolNames(t *testing.T) {
	available := []string{"read_file", "manage_todo", "todo_write", "list_workspace_dir", "extension_catalog", "tool_search"}
	for _, tc := range []struct {
		ask  string
		want []string
	}{
		{"todo", []string{"manage_todo", "todo_write"}},
		{"TodoWrite", []string{"todo_write", "manage_todo"}},
		{"read_workspace_file", []string{"read_file", "list_workspace_dir"}},
		{"bash", nil},
		{"", nil},
	} {
		if got := nearestToolNames(tc.ask, available, 5); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: got %v, want %v", tc.ask, got, tc.want)
		}
	}
	if got := nearestToolNames("todo", available, 1); len(got) != 1 {
		t.Errorf("the limit was ignored: %v", got)
	}
	// The caller puts two lists together, and a tool can be in both.
	if got := nearestToolNames("todo", []string{"manage_todo", "manage_todo"}, 5); len(got) != 1 {
		t.Errorf("a tool listed twice should be offered once: %v", got)
	}
}
