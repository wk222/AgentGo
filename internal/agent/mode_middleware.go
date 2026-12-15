package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

// ModeProfileMiddleware injects PyBot ModeProfile × ExecutionCanvas into system prompt.
type ModeProfileMiddleware struct {
	adk.BaseChatModelAgentMiddleware
	defaultMode SessionMode
}

func NewModeProfileMiddleware(defaultMode SessionMode) *ModeProfileMiddleware {
	if defaultMode.Profile == "" && defaultMode.Canvas == "" {
		defaultMode = DefaultSessionMode()
	}
	return &ModeProfileMiddleware{defaultMode: defaultMode}
}

func (m *ModeProfileMiddleware) resolveMode(ctx context.Context) SessionMode {
	if sm, ok := sessionModeFromContext(ctx); ok {
		return sm
	}
	return m.defaultMode.Normalized()
}

func (m *ModeProfileMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	sm := m.resolveMode(ctx)
	if len(state.ToolInfos) > 0 {
		state.ToolInfos = filterToolInfos(state.ToolInfos, sm, tools.DeclarationsFromContext(ctx))
	}
	if len(state.DeferredToolInfos) > 0 {
		state.DeferredToolInfos = filterToolInfos(state.DeferredToolInfos, sm, tools.DeclarationsFromContext(ctx))
	}
	hint := runHints(ctx, sm)
	injected := false
	for i, msg := range state.Messages {
		if msg.Role == schema.System {
			// Idempotent: this runs before every model call of a run, and the state
			// carries the rewritten message into the next call. Appending blindly made
			// the system prompt grow on each call and broke prefix caching.
			if !strings.Contains(msg.Content, hint) {
				state.Messages[i].Content = fmt.Sprintf("%s\n\n%s", msg.Content, hint)
			}
			injected = true
			break
		}
	}
	if !injected {
		state.Messages = append([]*schema.Message{schema.SystemMessage(hint)}, state.Messages...)
	}
	return ctx, state, nil
}
