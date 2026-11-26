package agent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/require"
)

// The wrap-up has to work on the handler stack the main agent really runs, not only alone: the stack rewrites what
// the model reads, and a notice that does not arrive as the last message does nothing.
func TestTheWrapUpReachesTheLastCallThroughTheMainAgentsHandlers(t *testing.T) {
	r := newPipelineTestRunner(t)
	ctx, _ := withToolUsageTracker(context.Background())
	hs, err := r.BuildADKHandlers(ctx, nil)
	require.NoError(t, err)
	// Governance would stop at an approval prompt for a tool nobody declared; it does not touch what the model reads.
	var handlers []adk.ChatModelAgentMiddleware
	for _, h := range hs {
		if strings.Contains(fmt.Sprintf("%T", h), "Governance") {
			continue
		}
		handlers = append(handlers, h)
	}

	var runs atomic.Int32
	type none struct{}
	noop, err := utils.InferTool("noop", "does nothing", func(context.Context, none) (string, error) {
		runs.Add(1)
		return "ok", nil
	})
	require.NoError(t, err)

	m := &scriptedModel{reply: toolOnly(func(int) *schema.Message { return schema.AssistantMessage("做完 A，没做 B。", nil) })}
	ag, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "t", Description: "t", Model: m, MaxIterations: 4, Handlers: handlers,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{noop}}},
	})
	require.NoError(t, err)
	iter := adk.NewRunner(ctx, adk.RunnerConfig{Agent: ag}).Query(ctx, "go")
	content, pause, _, err := r.drainADKEvents(ctx, iter, nil)
	require.NoError(t, err)
	require.Nil(t, pause)

	require.Equal(t, []int{4}, countInputsAsking(m), "the instruction must reach the last call and only it")
	last := m.inputs[3][len(m.inputs[3])-1]
	require.Equal(t, wrapUpInstruction, last.Content, "and be the last thing the model reads")
	require.Contains(t, content, "做完 A，没做 B。")
	require.Equal(t, 3, int(runs.Load()), "the last call is the report, not a fourth round of work")
}
