package agent

import (
	"context"
	"testing"

	"agentgo/internal/evidence"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

// The feeder half of the contract: whatever a tool returns enters the shared
// pool, so an outbound surface can later trace the number.
func TestToolReturnsFeedTheSharedPool(t *testing.T) {
	mw := newNumEvidenceMiddleware()
	fake := adk.InvokableToolCallEndpoint(func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		return `{"frame_calc": {"total": 8642.5}}`, nil
	})
	wrapped, err := mw.WrapInvokableToolCall(context.Background(), fake, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrapped(context.Background(), "{}"); err != nil {
		t.Fatal(err)
	}
	if err := evidence.SharedNumPool().Check("总量 8642.5"); err != nil {
		t.Fatalf("the tool return must have entered the pool: %v", err)
	}
}
