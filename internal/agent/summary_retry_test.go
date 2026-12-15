package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/schema"
)

// fakeSummaryClock moves summaryClock by hand for the length of a test.
func fakeSummaryClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	old := summaryClock
	summaryClock = func() time.Time { return now }
	t.Cleanup(func() { summaryClock = old })
	return &now
}

// A run that resumes (after an approval) is a new agent with new middleware. What a failed summary taught the
// session must not be lost with the old one.
func TestAFailedSummaryIsNotTriedAgainByTheMiddlewareOfTheNextResume(t *testing.T) {
	failing := &compactionTestModel{failure: context.DeadlineExceeded}
	ctx := WithSessionID(context.Background(), "sess-resume")
	state := &adk.ChatModelAgentState{Messages: []*schema.Message{schema.SystemMessage("base"), schema.UserMessage(strings.Repeat("history ", 1500)), schema.AssistantMessage("ok", nil), schema.UserMessage("current request")}}
	for resume := 0; resume < 4; resume++ {
		mw, err := summarization.NewTyped(ctx, contextSummaryConfig[*schema.Message](failing, CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}))
		if err != nil {
			t.Fatal(err)
		}
		wrapper := &resilientSummary[*schema.Message]{TypedChatModelAgentMiddleware: mw, timeout: time.Second}
		if _, out, err := wrapper.BeforeModelRewriteState(ctx, state, nil); err != nil || out != state {
			t.Fatalf("resume %d: a failed summary broke the model request: %v", resume, err)
		}
	}
	if failing.calls != 1 {
		t.Fatalf("the summary was tried %d times across 4 resumes of one session; the pause after a failure has to outlive the middleware", failing.calls)
	}
}

// Two sessions do not share what went wrong for one of them.
func TestAFailedSummaryDoesNotPauseAnotherSession(t *testing.T) {
	failing := &compactionTestModel{failure: context.DeadlineExceeded}
	state := &adk.ChatModelAgentState{Messages: []*schema.Message{schema.SystemMessage("base"), schema.UserMessage(strings.Repeat("history ", 1500)), schema.AssistantMessage("ok", nil), schema.UserMessage("current request")}}
	for _, id := range []string{"sess-a", "sess-b"} {
		ctx := WithSessionID(context.Background(), id)
		mw, err := summarization.NewTyped(ctx, contextSummaryConfig[*schema.Message](failing, CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}))
		if err != nil {
			t.Fatal(err)
		}
		wrapper := &resilientSummary[*schema.Message]{TypedChatModelAgentMiddleware: mw, timeout: time.Second}
		if _, _, err := wrapper.BeforeModelRewriteState(ctx, state, nil); err != nil {
			t.Fatal(err)
		}
	}
	if failing.calls != 2 {
		t.Fatalf("two sessions made %d summary attempts, want one each", failing.calls)
	}
}

func TestSummaryPausesGrowWithEachFailureAndStartOverAfterASuccess(t *testing.T) {
	now := fakeSummaryClock(t)
	retries, key := &summaryRetryStore{}, "sess-pauses"
	if !retries.mayRun(key) {
		t.Fatal("a session that never tried is held back")
	}
	for i, want := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		if got := retries.failed(key); got != want {
			t.Fatalf("failure %d in a row waits %v, want %v", i+1, got, want)
		}
		*now = now.Add(want - time.Second)
		if retries.mayRun(key) {
			t.Fatalf("failure %d: tried again a second before the pause was over", i+1)
		}
		*now = now.Add(time.Second)
		if !retries.mayRun(key) {
			t.Fatalf("failure %d: still held back when the pause is over", i+1)
		}
	}
	retries.worked(key)
	if retries.mayRun(key) {
		t.Fatal("a summary that worked is followed at once by another")
	}
	*now = now.Add(summaryAfterSuccess)
	if !retries.mayRun(key) {
		t.Fatal("held back after the pause that follows a success")
	}
	if got := retries.failed(key); got != time.Minute {
		t.Fatalf("the first failure after a success waits %v, want the shortest pause", got)
	}
}

// What a model call may take is the canvas's to say. A fixed twenty seconds was too short for some models, which
// failed the summary every time it was tried.
func TestTheSummaryMayTakeAsLongAsTheCanvasAllowsAModelCall(t *testing.T) {
	for _, c := range []ExecutionCanvas{CanvasFocused, CanvasBalanced, CanvasDeep} {
		p := CanvasPolicyFor(c)
		if got := summaryTimeout(p); got != p.LLMTimeout {
			t.Errorf("%s: the summary may take %v, the canvas allows a model call %v", c, got, p.LLMTimeout)
		}
	}
	if got := summaryTimeout(CanvasPolicy{}); got != summaryDefaultTimeout {
		t.Errorf("a policy without a time limit gives the summary %v, want %v", got, summaryDefaultTimeout)
	}
	ctx := WithSessionID(context.Background(), "sess-timeout")
	stack, err := BuildTypedMiddlewareStack[*schema.Message](ctx, &compactionTestModel{}, t.TempDir(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, mw := range stack {
		if rs, ok := mw.(*resilientSummary[*schema.Message]); ok {
			found = true
			if want := summaryTimeout(CanvasPolicyFromContext(ctx)); rs.timeout != want {
				t.Errorf("the summary middleware is built with %v, want %v", rs.timeout, want)
			}
		}
	}
	if !found {
		t.Fatal("the stack has no summary middleware")
	}
}

// The tools are not part of the count a threshold is written against, except where the model's window is known:
// there the whole request has to fit.
func TestToolsCountTowardTheSummaryOnlyWhereTheWindowIsKnown(t *testing.T) {
	policy := CanvasPolicyFor(CanvasBalanced)
	cfg := contextSummaryConfig[*schema.Message](nil, policy)
	tools := []*schema.ToolInfo{{Name: "big", Desc: strings.Repeat("description ", 6000)}}
	msgs := []*schema.Message{schema.SystemMessage("base"), schema.UserMessage(strings.Repeat("task ", 400))}
	count := func(ctx context.Context, withTools []*schema.ToolInfo) int {
		n, err := cfg.TokenCounter(ctx, &summarization.TypedTokenCounterInput[*schema.Message]{Messages: msgs, Tools: withTools})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if toolSchemaTokens(tools) < policy.SummarizationTokens/2 {
		t.Fatalf("the test's tools weigh %d, too little to show anything", toolSchemaTokens(tools))
	}
	conversation := count(context.Background(), nil)
	if conversation > cfg.Trigger.ContextTokens/4 {
		t.Fatalf("the test's conversation is not small: %d", conversation)
	}
	for _, ctx := range map[string]context.Context{
		"no window known":  context.Background(),
		"window 1 000 000": withLLMBudget(context.Background(), LLMSettings{ContextWindow: 1_000_000}),
		"window 200 000":   withLLMBudget(context.Background(), LLMSettings{ContextWindow: 200_000}),
	} {
		if n := count(ctx, tools); n != conversation {
			t.Errorf("the tools changed the count: %d with them, %d without", n, conversation)
		}
	}
	if n := count(withLLMBudget(context.Background(), LLMSettings{ContextWindow: 25_000}), tools); n <= cfg.Trigger.ContextTokens {
		t.Errorf("a request of %d tool tokens in a 25 000 window is not summarized (count %d, trigger %d)", toolSchemaTokens(tools), n, cfg.Trigger.ContextTokens)
	}
}
