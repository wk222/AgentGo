package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/sessions"
)

// scriptedModel answers from a function, and keeps what it was shown: the messages of every call and the names of
// the tools it was offered.
type scriptedModel struct {
	mu     sync.Mutex
	calls  int
	inputs [][]*schema.Message
	tools  [][]string
	reply  func(call int, in []*schema.Message) *schema.Message
}

func (m *scriptedModel) Generate(_ context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.inputs = append(m.inputs, append([]*schema.Message(nil), in...))
	var names []string
	for _, ti := range model.GetCommonOptions(&model.Options{}, opts...).Tools {
		names = append(names, ti.Name)
	}
	m.tools = append(m.tools, names)
	return m.reply(m.calls, in), nil
}

func (m *scriptedModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *scriptedModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func noopCall(call int) schema.ToolCall {
	return schema.ToolCall{ID: fmt.Sprintf("c%d", call), Function: schema.FunctionCall{Name: "noop", Arguments: "{}"}}
}

// toolOnly is a model that never stops asking for the noop tool, except when it is asked to wrap up, when it
// answers with whatIfAsked.
func toolOnly(whatIfAsked func(call int) *schema.Message) func(int, []*schema.Message) *schema.Message {
	return func(call int, in []*schema.Message) *schema.Message {
		if last := in[len(in)-1]; last.Role == schema.User && last.Content == wrapUpInstruction {
			return whatIfAsked(call)
		}
		return schema.AssistantMessage("", []schema.ToolCall{noopCall(call)})
	}
}

type wrapUpRun struct {
	content  string
	streamed string
	noopRuns int
	err      error
}

// runUnderBudget runs the model as the main agent would, with the wrap-up middleware on or off, and reads the
// run the way the runner does.
func runUnderBudget(t *testing.T, maxIterations int, m *scriptedModel, wrapUp bool, before ...adk.ChatModelAgentMiddleware) wrapUpRun {
	t.Helper()
	ctx, _ := withToolUsageTracker(context.Background())
	var runs atomic.Int32
	type none struct{}
	noop, err := utils.InferTool("noop", "does nothing", func(context.Context, none) (string, error) {
		runs.Add(1)
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	handlers := append([]adk.ChatModelAgentMiddleware(nil), before...)
	if wrapUp {
		mw := NewIterationWrapUpMiddleware()
		if mw == nil {
			t.Fatal("the wrap-up middleware is off by default")
		}
		handlers = append(handlers, mw)
	}
	ag, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "t", Description: "t", Model: m, MaxIterations: maxIterations, Handlers: handlers,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{noop}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	iter := adk.NewRunner(ctx, adk.RunnerConfig{Agent: ag}).Query(ctx, "go")
	var streamed strings.Builder
	content, pause, _, err := (&Runner{}).drainADKEvents(ctx, iter, func(s string) { streamed.WriteString(s) })
	if pause != nil {
		t.Fatalf("unexpected pause: %+v", pause)
	}
	return wrapUpRun{content: content, streamed: streamed.String(), noopRuns: int(runs.Load()), err: err}
}

// hostNotes appends what the host puts at the end of the conversation in real runs: a context note (and, with
// system set, a system reminder about tools). The model reads them as the end of the conversation.
type hostNotes struct {
	adk.BaseChatModelAgentMiddleware
	system bool
}

func (h *hostNotes) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	state.Messages = append(state.Messages, sessions.ContextMessage("runtime", "运行上下文（宿主提供的参考数据）"))
	if h.system {
		state.Messages = append(state.Messages, schema.SystemMessage("The following deferred tools are now available via tool_search"))
	}
	return ctx, state, nil
}

func countInputsAsking(m *scriptedModel) (asked []int) {
	for i, in := range m.inputs {
		for _, msg := range in {
			if msg.Role == schema.User && msg.Content == wrapUpInstruction {
				asked = append(asked, i+1)
				break
			}
		}
	}
	return asked
}

func TestTheLastCallOfARunIsSpentOnTheReport(t *testing.T) {
	const report = "A 已经做完，B 还没做：缺少账号。回复「继续」我接着做。"
	m := &scriptedModel{reply: toolOnly(func(int) *schema.Message { return schema.AssistantMessage(report, nil) })}
	got := runUnderBudget(t, 3, m, true)

	if got.err != nil {
		t.Fatalf("a run that ends on its report is not an error: %v", got.err)
	}
	if m.calls != 3 || got.noopRuns != 2 {
		t.Fatalf("model calls=%d tool runs=%d, want 3 and 2: the last call is the report, not more work", m.calls, got.noopRuns)
	}
	if asked := countInputsAsking(m); len(asked) != 1 || asked[0] != 3 {
		t.Fatalf("the instruction must reach exactly the last call (3), reached %v", asked)
	}
	if last := m.inputs[2][len(m.inputs[2])-1]; last.Content != wrapUpInstruction || last.Role != schema.User {
		t.Fatalf("the instruction must be the last message the model reads, got %q (%s)", last.Content, last.Role)
	}
	if !strings.HasPrefix(got.content, report) || !strings.HasPrefix(got.streamed, report) {
		t.Fatalf("the person reads the report first; content=%q streamed=%q", got.content, got.streamed)
	}
	if !strings.HasSuffix(got.content, iterationLimitNotice) || !strings.HasSuffix(got.streamed, iterationLimitNotice) {
		t.Fatalf("the notice that tells the person how to go on must close the run, content=%q streamed=%q", got.content, got.streamed)
	}
	if strings.Count(got.content, iterationLimitNotice) != 1 {
		t.Fatalf("the notice must appear once: %q", got.content)
	}
	// Providers reject a history full of tool calls when no tool is offered; the report call keeps the tool list.
	if len(m.tools[2]) == 0 {
		t.Fatal("the last call must still be offered the tools it has been using")
	}
}

func TestAReportThatAlsoAsksForToolsKeepsTheWordsAndDropsTheCalls(t *testing.T) {
	const report = "已完成 A，B 还没做。"
	m := &scriptedModel{reply: toolOnly(func(call int) *schema.Message {
		return schema.AssistantMessage(report, []schema.ToolCall{noopCall(call)})
	})}
	got := runUnderBudget(t, 3, m, true)

	if got.err != nil {
		t.Fatalf("unexpected error: %v", got.err)
	}
	if got.noopRuns != 2 {
		t.Fatalf("the tool asked for next to the report ran (%d runs): it would run after the model had already summed up", got.noopRuns)
	}
	if m.calls != 3 {
		t.Fatalf("model calls=%d, want 3", m.calls)
	}
	if !strings.Contains(got.content, report) || strings.Count(got.content, iterationLimitNotice) != 1 {
		t.Fatalf("content=%q", got.content)
	}
}

func TestACallThatOnlyAsksForToolsOnTheLastTurnEndsAtTheLimitAsBefore(t *testing.T) {
	m := &scriptedModel{reply: toolOnly(func(call int) *schema.Message {
		return schema.AssistantMessage("", []schema.ToolCall{noopCall(call)})
	})}
	got := runUnderBudget(t, 3, m, true)

	if got.err != nil {
		t.Fatalf("hitting the limit is not an error: %v", got.err)
	}
	if m.calls != 3 || got.noopRuns != 3 {
		t.Fatalf("model calls=%d tool runs=%d, want 3 and 3: with nothing said the calls are not dropped", m.calls, got.noopRuns)
	}
	if strings.Count(got.content, iterationLimitNotice) != 1 || strings.Count(got.streamed, iterationLimitNotice) != 1 {
		t.Fatalf("the limit notice must appear exactly once; content=%q streamed=%q", got.content, got.streamed)
	}
}

func TestARunThatFinishesInTimeIsNeverToldToWrapUp(t *testing.T) {
	m := &scriptedModel{reply: func(call int, _ []*schema.Message) *schema.Message {
		if call < 3 {
			return schema.AssistantMessage("", []schema.ToolCall{noopCall(call)})
		}
		return schema.AssistantMessage("全部完成。", nil)
	}}
	got := runUnderBudget(t, 6, m, true)

	if got.err != nil || got.content != "全部完成。" {
		t.Fatalf("content=%q err=%v, want the model's own answer and nothing added", got.content, got.err)
	}
	if asked := countInputsAsking(m); len(asked) != 0 {
		t.Fatalf("the instruction reached call(s) %v of a run that never came near its limit", asked)
	}
}

// The first live check found a last call that ended with the host's context note, not with the tool result, and a
// guard that looked only at the final message never asked it to wrap up.
func TestTheNoticeStillReachesTheLastCallWhenTheHostAddsNotesAfterTheToolResults(t *testing.T) {
	for _, withSystem := range []bool{false, true} {
		t.Run(fmt.Sprintf("system=%v", withSystem), func(t *testing.T) {
			m := &scriptedModel{reply: toolOnly(func(int) *schema.Message { return schema.AssistantMessage("做完 A，没做 B。", nil) })}
			got := runUnderBudget(t, 3, m, true, &hostNotes{system: withSystem})

			if asked := countInputsAsking(m); len(asked) != 1 || asked[0] != 3 {
				t.Fatalf("the instruction must reach exactly the last call (3), reached %v", asked)
			}
			in := m.inputs[2]
			if last := in[len(in)-1]; last.Content != wrapUpInstruction {
				t.Fatalf("the instruction must be the last message the model reads, got %q", last.Content)
			}
			if got.err != nil || got.noopRuns != 2 || !strings.HasPrefix(got.content, "做完 A，没做 B。") {
				t.Fatalf("tool runs=%d err=%v content=%q", got.noopRuns, got.err, got.content)
			}
		})
	}
}

// Notes after the question are not work either: with a budget of one call that call answers the question.
func TestHostNotesAfterTheQuestionDoNotMakeTheFirstCallALastCall(t *testing.T) {
	m := &scriptedModel{reply: func(int, []*schema.Message) *schema.Message { return schema.AssistantMessage("你好。", nil) }}
	got := runUnderBudget(t, 1, m, true, &hostNotes{system: true})

	if got.err != nil || got.content != "你好。" || len(countInputsAsking(m)) != 0 {
		t.Fatalf("content=%q err=%v asked=%v", got.content, got.err, countInputsAsking(m))
	}
}

func TestPartwayThroughWork(t *testing.T) {
	user := schema.UserMessage("go")
	call := schema.AssistantMessage("", []schema.ToolCall{noopCall(1)})
	result := &schema.Message{Role: schema.Tool, ToolCallID: "c1", Content: "ok"}
	note := sessions.ContextMessage("runtime", "运行上下文")
	sys := schema.SystemMessage("reminder")
	for name, c := range map[string]struct {
		msgs []*schema.Message
		want bool
	}{
		"nothing":                       {nil, false},
		"only the question":             {[]*schema.Message{user}, false},
		"question and a note":           {[]*schema.Message{user, note}, false},
		"question and a reminder":       {[]*schema.Message{user, sys}, false},
		"a result":                      {[]*schema.Message{user, call, result}, true},
		"a result and a note":           {[]*schema.Message{user, call, result, note}, true},
		"a result and a reminder":       {[]*schema.Message{user, call, result, sys}, true},
		"a result, a note, a reminder":  {[]*schema.Message{user, call, result, note, sys}, true},
		"the user spoke after a result": {[]*schema.Message{user, call, result, schema.UserMessage("wait")}, false},
		"the model spoke last":          {[]*schema.Message{user, call, result, schema.AssistantMessage("hi", nil)}, false},
	} {
		if got := partwayThroughWork(c.msgs); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

// Models narrate: "let me look at the file" next to the call that looks at it. Dropping the call of an ordinary
// turn because it came with words would stop the work for no reason.
func TestNarratedToolCallsOfAnOrdinaryTurnAreLeftAlone(t *testing.T) {
	m := &scriptedModel{reply: func(call int, _ []*schema.Message) *schema.Message {
		if call == 1 {
			return schema.AssistantMessage("我先看看。", []schema.ToolCall{noopCall(call)})
		}
		return schema.AssistantMessage("好了。", nil)
	}}
	got := runUnderBudget(t, 6, m, true)

	if got.err != nil || got.noopRuns != 1 {
		t.Fatalf("tool runs=%d err=%v, want the narrated call to run once", got.noopRuns, got.err)
	}
	if !strings.Contains(got.content, "好了。") || strings.Contains(got.content, iterationLimitNotice) {
		t.Fatalf("content=%q", got.content)
	}
}

func TestAQuestionAnsweredInOneCallIsNotMistakenForAWrapUp(t *testing.T) {
	m := &scriptedModel{reply: func(int, []*schema.Message) *schema.Message { return schema.AssistantMessage("你好。", nil) }}
	got := runUnderBudget(t, 1, m, true)

	if got.err != nil || got.content != "你好。" {
		t.Fatalf("content=%q err=%v: with a budget of one call that call is the answer", got.content, got.err)
	}
	if asked := countInputsAsking(m); len(asked) != 0 {
		t.Fatalf("a run's first call was told to wrap up although it had done nothing: %v", asked)
	}
}

// Without the middleware the same run ends the way it always did, which shows the tests above are about the
// middleware and not about something the framework does by itself.
func TestWithoutTheMiddlewareTheLastCallIsMoreWork(t *testing.T) {
	m := &scriptedModel{reply: toolOnly(func(int) *schema.Message { return schema.AssistantMessage("总结", nil) })}
	got := runUnderBudget(t, 3, m, false)

	if got.noopRuns != 3 || strings.Contains(got.content, "总结") {
		t.Fatalf("tool runs=%d content=%q: without the middleware all three calls are work", got.noopRuns, got.content)
	}
	if strings.Count(got.content, iterationLimitNotice) != 1 {
		t.Fatalf("content=%q", got.content)
	}
}

func TestWrapUpCanBeSwitchedOff(t *testing.T) {
	t.Setenv("AGENTGO_ITERATION_WRAPUP", "0")
	if NewIterationWrapUpMiddleware() != nil {
		t.Fatal("AGENTGO_ITERATION_WRAPUP=0 did not turn the wrap-up off")
	}
}

// The main agent's handler list must carry it, after everything that rewrites what the model reads.
func TestTheMainAgentsHandlersEndWithTheWrapUp(t *testing.T) {
	r := &Runner{}
	hs, err := r.BuildADKHandlers(context.Background(), &scriptedModel{reply: func(int, []*schema.Message) *schema.Message { return schema.AssistantMessage("", nil) }})
	if err != nil {
		t.Skipf("the full handler stack needs more of the runner than this test sets up: %v", err)
	}
	if len(hs) == 0 {
		t.Fatal("no handlers")
	}
	if _, ok := hs[len(hs)-1].(*iterationWrapUpMiddleware); !ok {
		t.Fatalf("last handler is %T, want the wrap-up: anything after the session spine could rewrite the notice away", hs[len(hs)-1])
	}
}
