package agent

import (
	"context"

	"agentgo/internal/evidence"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

var defaultNumPool = evidence.SharedNumPool()

// numEvidenceMiddleware harvests the numbers in every tool return into the
// shared pool. It is the feeder half of "数字不经过模型的手"; the checker half
// lives at the outbound surfaces (channel send).
type numEvidenceMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

func newNumEvidenceMiddleware() adk.ChatModelAgentMiddleware { return &numEvidenceMiddleware{} }

func (m *numEvidenceMiddleware) WrapInvokableToolCall(
	_ context.Context,
	endpoint adk.InvokableToolCallEndpoint,
	_ *adk.ToolContext,
) (adk.InvokableToolCallEndpoint, error) {
	return func(ctx context.Context, args string, opts ...tool.Option) (string, error) {
		out, err := endpoint(ctx, args, opts...)
		if err == nil && out != "" {
			defaultNumPool.Add(out)
		}
		return out, err
	}, nil
}
