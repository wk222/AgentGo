package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

// makesThenUsesModel is a model that asks for one tool that creates another, then looks for the new tool in its
// own tool list and calls it. What it saw on each call is kept, so a test can read what it was told.
type makesThenUsesModel struct {
	rec *toolSightings
}

type toolSightings struct {
	mu    sync.Mutex
	calls [][]string
}

func (s *toolSightings) add(names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, names)
}

func (s *toolSightings) snapshot() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.calls...)
}

func toolNamesOf(infos []*schema.ToolInfo) []string {
	names := make([]string, 0, len(infos))
	for _, ti := range infos {
		if ti != nil {
			names = append(names, ti.Name)
		}
	}
	return names
}

func (m makesThenUsesModel) Generate(_ context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	seen := toolNamesOf(model.GetCommonOptions(&model.Options{}, opts...).Tools)
	m.rec.add(seen)
	results := 0
	for _, msg := range messages {
		if msg.Role == schema.Tool {
			results++
		}
	}
	call := func(id, name string) *schema.Message {
		return schema.AssistantMessage("", []schema.ToolCall{{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: "{}"}}})
	}
	switch results {
	case 0:
		return call("c1", "make_late_tool"), nil
	case 1:
		for _, n := range seen {
			if n == "late_pct" {
				return call("c2", "late_pct"), nil
			}
		}
		return schema.AssistantMessage("the new tool was never offered", nil), nil
	default:
		return schema.AssistantMessage("carried on", nil), nil
	}
}

func (m makesThenUsesModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m makesThenUsesModel) WithTools(infos []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	m.rec.add(toolNamesOf(infos))
	return m, nil
}

// A tool made in the middle of a run is in the model's tool list from its next call, and runs when called. Before,
// tool_search answered "matches: null" for it and the model gave up on a tool it had just written.
func TestAToolMadeInTheMiddleOfARunIsOfferedToTheModelAndRuns(t *testing.T) {
	for name, sm := range map[string]SessionMode{
		"admin":     {Profile: ModeAdmin, Canvas: CanvasDeep},
		"assistant": {Profile: ModeAssistant},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPipelineTestRunner(t)
			r.toolReg = tools.NewRegistry()
			r.toolReg.SetDynamicSandbox(t.TempDir())
			// One tool that exists from the start, so the node has something to be built with.
			maker, err := utils.InferTool("make_late_tool", "makes late_pct", func(_ context.Context, _ struct{}) (string, error) {
				err := r.toolReg.RegisterDynamicTool(tools.DynamicToolDef{Name: "late_pct", Description: "百分比", Parameters: "{}", Code: "print('ran late_pct')"})
				if err != nil {
					return "", err
				}
				return "made", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			r.toolReg.AddTool(maker)

			rec := &toolSightings{}
			m := makesThenUsesModel{rec: rec}
			ctx := BindRunContext(WithSessionMode(context.Background(), sm), "late-tool")
			handlers, err := r.BuildADKHandlers(ctx, m)
			if err != nil {
				t.Fatal(err)
			}
			a, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
				Name: "late-tool", Description: "test", Model: m, Handlers: handlers, MaxIterations: 6,
				ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: r.toolsNodeConfig([]tool.BaseTool{maker})},
			})
			if err != nil {
				t.Fatal(err)
			}
			var told []string
			var final string
			it := adk.NewRunner(ctx, adk.RunnerConfig{Agent: a}).Run(ctx, []adk.Message{schema.UserMessage("go")})
			for {
				ev, ok := it.Next()
				if !ok {
					break
				}
				if ev.Err != nil {
					t.Fatalf("the run ended with an error: %v", ev.Err)
				}
				if ev.Output == nil || ev.Output.MessageOutput == nil {
					continue
				}
				mv := ev.Output.MessageOutput
				switch {
				case mv.Role == schema.Tool || (mv.Message != nil && mv.Message.Role == schema.Tool):
					told = append(told, toolMessageText(mv))
				case mv.Message != nil && len(mv.Message.ToolCalls) == 0:
					final = mv.Message.Content
				}
			}
			if final != "carried on" {
				t.Fatalf("final %q, told %q, the model saw %v: the new tool was not offered or did not run", final, told, rec.snapshot())
			}
			if len(told) != 2 || !strings.Contains(told[1], "ran late_pct") {
				t.Errorf("the new tool's result should have come back: %q", told)
			}
		})
	}
}

// A tool the mode hides stays hidden when it appears late.
func TestALateToolTheModeHidesIsNotOffered(t *testing.T) {
	reg := tools.NewRegistry()
	reg.SetDynamicSandbox(t.TempDir())
	sm := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	mw := newLateToolsMiddleware(reg, sm)
	if err := reg.RegisterDynamicTool(tools.DynamicToolDef{Name: "late_pct", Description: "百分比", Parameters: "{}", Code: "print(1)"}); err != nil {
		t.Fatal(err)
	}
	state := &adk.ChatModelAgentState{}
	_, out, err := mw.BeforeModelRewriteState(context.Background(), state, nil)
	if err != nil {
		t.Fatal(err)
	}
	access := sm.toolAccessIn(true, reg.Declarations())
	offered := false
	for _, ti := range out.ToolInfos {
		if ti.Name == "late_pct" {
			offered = true
		}
	}
	if offered != access.reachable("late_pct") {
		t.Errorf("offered=%v but the mode says reachable=%v: the middleware must follow the mode", offered, access.reachable("late_pct"))
	}
}

// A team member's mail tools are in its tool list without a tool_search; the manager and plain chats do not get
// them, and a tool that is already in the list is not added twice.
func TestAMembersMailToolsAreOfferedDirectlyAndOnlyToMembers(t *testing.T) {
	reg := tools.NewRegistry()
	reg.SetDynamicSandbox(t.TempDir())
	for _, name := range memberMailToolNames {
		mail, err := utils.InferTool(name, "mail", func(_ context.Context, _ struct{}) (string, error) { return "", nil })
		if err != nil {
			t.Fatal(err)
		}
		reg.Declare(tools.Spec{Name: name, Source: "builtin", Deferred: true})
		reg.AddTool(mail)
	}
	mw := newLateToolsMiddleware(reg, SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep})

	_, plain, err := mw.BeforeModelRewriteState(context.Background(), &adk.ChatModelAgentState{}, nil)
	if err != nil || len(plain.ToolInfos) != 0 {
		t.Fatalf("a run that is not a member's gets no mail tools: %v %v", toolNamesOf(plain.ToolInfos), err)
	}

	ctx := withMember(context.Background(), memberIdentity{Parent: "mgr", ID: "m1", Name: "工程师"})
	already := &adk.ChatModelAgentState{ToolInfos: []*schema.ToolInfo{{Name: checkInboxTool}}}
	_, out, err := mw.BeforeModelRewriteState(ctx, already, nil)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, n := range toolNamesOf(out.ToolInfos) {
		count[n]++
	}
	for _, name := range memberMailToolNames {
		if count[name] != 1 {
			t.Errorf("%s must be offered exactly once, saw %v", name, count)
		}
	}

	t.Setenv("AGENTGO_MEMBER_MAIL", "0")
	_, off, _ := mw.BeforeModelRewriteState(ctx, &adk.ChatModelAgentState{}, nil)
	if len(off.ToolInfos) != 0 {
		t.Errorf("with member mail switched off nothing is offered: %v", toolNamesOf(off.ToolInfos))
	}
}
