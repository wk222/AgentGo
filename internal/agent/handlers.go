package agent

import (
	"context"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/dynamictool/toolsearch"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/governance"
)

// BuildADKHandlers wires workspace/memory, official Eino middlewares, and optional toolsearch.
// MemoryMiddleware.AfterAgent runs here on successful ADK termination (framework applyAfterAgent).
func (r *Runner) BuildADKHandlers(ctx context.Context, chatModel model.ToolCallingChatModel) ([]adk.ChatModelAgentMiddleware, error) {
	return r.buildADKHandlers(ctx, chatModel, nil)
}

// buildADKHandlers is BuildADKHandlers with another model for the context
// summary; nil keeps the chat model on it.
func (r *Runner) buildADKHandlers(ctx context.Context, chatModel model.ToolCallingChatModel, summaryModel model.BaseModel[*schema.Message]) ([]adk.ChatModelAgentMiddleware, error) {
	root := r.workspaceRoot
	if scoped, ok := governance.WorkspaceRootFromContext(ctx); ok {
		root = scoped
	}
	stack, err := BuildTypedMiddlewareStackWithSummary[*schema.Message](ctx, chatModel, summaryModel, root, r.dataDir, r.bgCoord)
	if err != nil {
		return nil, err
	}

	var handlers []adk.ChatModelAgentMiddleware
	execution := r.toolExecutionHandlers(ctx)
	handlers = append(handlers, NewModeProfileMiddleware(r.SessionMode()))
	// Contributed model-view changes (see model_view.go). Armor-break's rollback used to be a
	// middleware compiled in here; it is now one of these, so the runtime no longer has to know
	// which continuations need to rewrite the view.
	if len(r.ModelViewHooks()) > 0 {
		handlers = append(handlers, NewModelViewMiddleware(r))
	}
	handlers = append(handlers, execution.errors)
	if r.wsMW != nil {
		handlers = append(handlers, r.wsMW)
	}
	if self, ok := memberFrom(ctx); r.memMW != nil && !(ok && self.Scripted) {
		handlers = append(handlers, r.memMW)
	}
	handlers = append(handlers, stack...)

	if r.toolReg != nil {
		sm := SessionModeFromContext(ctx)
		dyn := RegistryDynamicToolsForMode(r.toolReg, sm)
		if len(dyn) > 0 {
			ts, err := toolsearch.New(ctx, toolSearchConfig(ctx, &toolsearch.Config{DynamicTools: dyn}))
			if err != nil {
				return handlers, err
			}
			handlers = append(handlers, ts)
		}
		if late := newLateToolsMiddleware(r.toolReg, sm); late != nil {
			handlers = append(handlers, late)
		}
	}
	handlers = append(handlers, execution.calls...)

	// Session spine: final model-context projection. Tool outcome conversion stays outside observers and governance.
	var taskProvider func(context.Context) []string
	if r.adminRunner != nil {
		taskProvider = r.adminRunner.GetActiveTaskGoals
	}
	handlers = append(handlers, NewSessionSpineMiddleware(SessionSpineConfig{
		WorkspaceRoot:      root,
		Kernel:             r.SessionKernel(),
		EpisodicCompressor: r.episodicCompressor,
		GetDurableTasks:    taskProvider,
		MaxActiveTurns:     maxActiveTurnsFor(ctx),
		Store:              r.sessStore,
		DataDir:            r.dataDir,
	}))
	// The completion gate sits before the wrap-up: on the run's last calls it steps aside and the wrap-up has them.
	if gate := NewCompletionGateMiddleware(); gate != nil {
		handlers = append(handlers, gate)
	}
	// Last, after the spine: the notice it adds to the run's final call is not part of the conversation, so nothing
	// that reads the conversation (the spine's attachment matching and compaction) should see it.
	if wrap := NewIterationWrapUpMiddleware(); wrap != nil {
		handlers = append(handlers, wrap)
	}

	return handlers, nil
}
