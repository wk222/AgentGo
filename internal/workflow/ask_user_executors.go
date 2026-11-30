package workflow

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/compose"
)

// AskUserNodeExecutor pauses the compose graph for human input (Eino StatefulInterrupt + ResumeWithData).
type AskUserNodeExecutor struct{}

func (e *AskUserNodeExecutor) Execute(ctx context.Context, n Node, input, last string, rc RunContext) (string, error) {
	prompt := strings.TrimSpace(n.Prompt)
	if prompt == "" && n.Config != nil {
		if s, ok := n.Config["prompt"].(string); ok {
			prompt = strings.TrimSpace(s)
		}
	}
	if prompt == "" {
		prompt = strings.TrimSpace(last)
	}
	wasInterrupted, hasState, saved := compose.GetInterruptState[askUserState](ctx)
	// On resume the node runs again with the data it had when it paused, which is not the previous node's output:
	// after a restart `last` is empty. The prompt that was shown is in the saved state, so use that instead of failing.
	if prompt == "" && wasInterrupted && hasState {
		prompt = strings.TrimSpace(saved.Prompt)
	}
	if prompt == "" {
		return "", fmt.Errorf("ask_user node %s: prompt required", n.ID)
	}
	if rc.CheckPointStore == nil {
		return "", fmt.Errorf("ask_user node %s: checkpoint store required (enable AGENTGO_WORKFLOW_CHECKPOINT)", n.ID)
	}
	if wasInterrupted && hasState {
		if isResume, hasData, rd := compose.GetResumeContext[waitResumeData](ctx); isResume && hasData && rd.Payload != "" {
			return rd.Payload, nil
		}
		if isResume, hasData, s := compose.GetResumeContext[string](ctx); isResume && hasData && s != "" {
			return s, nil
		}
		if isResume, hasData, m := compose.GetResumeContext[map[string]any](ctx); isResume && hasData {
			if a, ok := m["answer"].(string); ok && a != "" {
				return a, nil
			}
			if p, ok := m["payload"].(string); ok && p != "" {
				return p, nil
			}
		}
	}
	return "", compose.StatefulInterrupt(ctx,
		map[string]any{"kind": "ask_user", "prompt": prompt},
		askUserState{Prompt: prompt},
	)
}
