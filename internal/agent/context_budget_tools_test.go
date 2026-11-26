package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// heavyToolInfos builds a tool set whose schemas alone weigh far more than the budget the tests use, the
// way a build carrying office, browser and workflow tools does.
func heavyToolInfos(n, descChars int) []*schema.ToolInfo {
	out := make([]*schema.ToolInfo, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, &schema.ToolInfo{
			Name: fmt.Sprintf("heavy_tool_%d", i),
			Desc: strings.Repeat("what this tool does and when to pick it. ", descChars/40),
		})
	}
	return out
}

// The canvas budget bounds history and tool output, which the gate can tighten. The tool schemas are fixed
// for the session, so they must not be charged to it: a run that carries many tools used to die on its
// fourth model call with "estimated context 36022 tokens exceeds configured input budget 32768" although
// its conversation was a few thousand tokens and there was nothing left to compact.
func TestToolSchemasAreNotChargedToTheConversationBudget(t *testing.T) {
	spine := NewSessionSpineMiddleware(SessionSpineConfig{})
	ctx := WithCanvasPolicy(context.Background(), CanvasPolicy{ContextTokenBudget: 4000})
	state := &adk.ChatModelAgentState{
		Messages:  []*schema.Message{schema.SystemMessage("BASE"), schema.UserMessage("write a small server")},
		ToolInfos: heavyToolInfos(12, 4000),
	}
	if _, _, err := spine.BeforeModelRewriteState(ctx, state, nil); err != nil {
		t.Fatalf("a short conversation was refused because of the tool schemas: %v", err)
	}
}

// The budget is still a budget: a conversation that is itself too large is refused, because the current
// user request is protected and there is nothing the gate may drop. Excluding the schemas must not turn
// the gate into a no-op.
func TestAConversationOverTheBudgetIsStillRefused(t *testing.T) {
	spine := NewSessionSpineMiddleware(SessionSpineConfig{})
	ctx := WithCanvasPolicy(context.Background(), CanvasPolicy{ContextTokenBudget: 4000})
	huge := strings.Repeat("the current request is large. ", 4000)
	state := &adk.ChatModelAgentState{
		Messages:  []*schema.Message{schema.SystemMessage("BASE"), schema.UserMessage(huge)},
		ToolInfos: heavyToolInfos(2, 400),
	}
	_, _, err := spine.BeforeModelRewriteState(ctx, state, nil)
	if err == nil {
		t.Fatal("a protected request over the budget was let through")
	}
	if !strings.Contains(err.Error(), "budget") {
		t.Errorf("the error should say why: %v", err)
	}
}

func TestConversationTokensLeavesOutOnlyTheToolSchemas(t *testing.T) {
	r := ContextBudgetReport{
		TotalTokens: 30000,
		Segments: []ContextSegment{
			{Source: "history", TokenCount: 5000},
			{Source: "system_rules", TokenCount: 2000},
			{Source: "tool_schemas", TokenCount: 23000},
		},
	}
	if got := r.ConversationTokens(); got != 7000 {
		t.Errorf("ConversationTokens = %d, want 7000", got)
	}
	// A report with no schema segment is unchanged.
	r.Segments = r.Segments[:2]
	r.TotalTokens = 7000
	if got := r.ConversationTokens(); got != 7000 {
		t.Errorf("without schemas ConversationTokens = %d, want 7000", got)
	}
	// Never negative, whatever the segments claim.
	r.TotalTokens = 10
	r.Segments = []ContextSegment{{Source: "tool_schemas", TokenCount: 99}}
	if got := r.ConversationTokens(); got != 0 {
		t.Errorf("ConversationTokens = %d, want 0", got)
	}
}
