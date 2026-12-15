package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// summaryModel records what it was asked and answers or fails on demand.
type summaryModel struct {
	calls int
	reply string
	fail  error
	input []*schema.Message
}

func (m *summaryModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.calls++
	m.input = input
	if m.fail != nil {
		return nil, m.fail
	}
	return schema.AssistantMessage(m.reply, nil), nil
}

func (m *summaryModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("not used")
}

func summaryState() *adk.ChatModelAgentState {
	return &adk.ChatModelAgentState{Messages: []*schema.Message{
		schema.SystemMessage("base"),
		schema.UserMessage(strings.Repeat("history ", 1500)),
		schema.AssistantMessage("ok", nil),
		schema.UserMessage("current request"),
	}}
}

// The fast model answers, so the chat model is not asked at all.
func TestTheFastModelSummarizesWhenItCan(t *testing.T) {
	base := &summaryModel{reply: "from the chat model"}
	fast := &summaryModel{reply: "from the fast model"}
	policy := CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}

	mw, err := summarization.NewTyped(context.Background(), contextSummaryConfigWithFastModel[*schema.Message](base, fast, policy))
	if err != nil {
		t.Fatal(err)
	}
	wrapper := &resilientSummary[*schema.Message]{TypedChatModelAgentMiddleware: mw, timeout: 0}
	if _, _, err := wrapper.BeforeModelRewriteState(WithSessionID(context.Background(), "sess-fast-ok"), summaryState(), nil); err != nil {
		t.Fatalf("the summary broke the model request: %v", err)
	}
	if fast.calls != 1 {
		t.Fatalf("the fast model was called %d times, want 1", fast.calls)
	}
	if base.calls != 0 {
		t.Fatalf("the chat model must not be asked when the fast model answered, calls = %d", base.calls)
	}
}

// A fast model that fails hands the summary to the chat model once, without a wait.
func TestAFailedFastSummaryFallsBackToTheChatModel(t *testing.T) {
	base := &summaryModel{reply: strings.Repeat("summary ", 40)}
	fast := &summaryModel{fail: errors.New("fast upstream down")}
	policy := CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}

	mw, err := summarization.NewTyped(context.Background(), contextSummaryConfigWithFastModel[*schema.Message](base, fast, policy))
	if err != nil {
		t.Fatal(err)
	}
	wrapper := &resilientSummary[*schema.Message]{TypedChatModelAgentMiddleware: mw, timeout: 0}
	if _, out, err := wrapper.BeforeModelRewriteState(WithSessionID(context.Background(), "sess-fast-fail"), summaryState(), nil); err != nil {
		t.Fatalf("the fallback summary broke the model request: %v", err)
	} else if out == nil {
		t.Fatal("the fallback produced no state")
	}
	if fast.calls != 1 || base.calls != 1 {
		t.Fatalf("calls: fast=%d base=%d, want 1 and 1", fast.calls, base.calls)
	}
}

// The fallback must be asked for a summary, not to continue the conversation:
// the middleware's own instruction messages go on both ends of the input.
func TestTheFallbackInputAsksForASummary(t *testing.T) {
	base := &summaryModel{reply: strings.Repeat("summary ", 40)}
	fast := &summaryModel{fail: errors.New("fast upstream down")}
	policy := CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}

	mw, err := summarization.NewTyped(context.Background(), contextSummaryConfigWithFastModel[*schema.Message](base, fast, policy))
	if err != nil {
		t.Fatal(err)
	}
	wrapper := &resilientSummary[*schema.Message]{TypedChatModelAgentMiddleware: mw, timeout: 0}
	if _, _, err := wrapper.BeforeModelRewriteState(WithSessionID(context.Background(), "sess-fast-shape"), summaryState(), nil); err != nil {
		t.Fatalf("the fallback summary broke the model request: %v", err)
	}

	in := base.input
	if len(in) < 3 {
		t.Fatalf("the fallback input is too short to carry instructions: %d messages", len(in))
	}
	if in[0].Role != schema.System {
		t.Fatalf("the fallback input must open with the summarization system instruction, got role %q", in[0].Role)
	}
	last := in[len(in)-1]
	if last.Role != schema.User || !strings.Contains(last.Content, "交接摘要") {
		t.Fatalf("the fallback input must end with the summary instruction, got role %q content %.40q", last.Role, last.Content)
	}
	for _, m := range in[1 : len(in)-1] {
		if m.Role == schema.System {
			t.Fatal("the conversation's own leading system messages must not be sent twice")
		}
	}
}

// Without a fast model the configuration is exactly the one that was there before.
func TestNoFastModelLeavesTheChatModelOnTheSummary(t *testing.T) {
	base := &summaryModel{reply: "from the chat model"}
	policy := CanvasPolicy{SummarizationTokens: 500, ContextTokenBudget: 1000}

	cfg := contextSummaryConfigWithFastModel[*schema.Message](base, nil, policy)
	if cfg.Model != model.BaseModel[*schema.Message](base) {
		t.Fatal("the chat model must stay on the summary when no fast model is given")
	}
	if cfg.Failover != nil {
		t.Fatal("there is nothing to fail over to without a fast model")
	}
}
