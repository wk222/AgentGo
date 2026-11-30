package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"agentgo/internal/governance"

	"github.com/cloudwego/eino/components/tool/utils"
)

// session_workspace: inspect, merge or discard the calling session's
// copy-on-write workspace fork. The host (bridge layer) wires the runner's
// fork registry in through SetSessionWorkspaceHandler.

type SessionWorkspaceHandler interface {
	// ForkDiff lists the fork-vs-base changes of the session.
	ForkDiff(ctx context.Context, sessionID string) (any, error)
	// ForkMerge applies the session's non-conflicting changes into the shared
	// workspace and discards the fork. Conflicts are reported, never resolved.
	ForkMerge(ctx context.Context, sessionID string) (any, error)
	// ForkDiscard drops the fork without merging. The work in it is lost.
	ForkDiscard(ctx context.Context, sessionID string) (any, error)
	// ForkActive reports whether the session currently runs inside a fork.
	ForkActive(sessionID string) bool
}

var (
	sessionWsMu      sync.RWMutex
	sessionWsHandler SessionWorkspaceHandler
)

// SetSessionWorkspaceHandler wires the host's fork registry into the session_workspace tool.
func SetSessionWorkspaceHandler(h SessionWorkspaceHandler) {
	sessionWsMu.Lock()
	sessionWsHandler = h
	sessionWsMu.Unlock()
}

type sessionWorkspaceInput struct {
	Action string `json:"action" jsonschema:"description='status' (am I in a fork)\\, 'diff' (my changes vs the shared workspace)\\, 'merge' (apply my changes back and close the fork) or 'discard' (drop the fork without merging)"`
}

type sessionWorkspaceOutput struct {
	Success bool   `json:"success"`
	Action  string `json:"action"`
	Result  any    `json:"result,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RegisterSessionWorkspaceTool registers `session_workspace`.
func RegisterSessionWorkspaceTool(r *Registry) error {
	t, err := utils.InferTool("session_workspace",
		"Inspect, merge or discard THIS conversation's private workspace copy (present only when per-session workspaces are enabled). "+
			"Your edits live in a private copy of the shared workspace; nothing you write is visible to other conversations or the user until you merge. "+
			"'diff' lists your changes; 'merge' applies them into the shared workspace (conflicting paths, changed on both sides, are reported and left untouched); "+
			"'discard' drops everything. Merge when the task is complete and verified.",
		func(ctx context.Context, in sessionWorkspaceInput) (sessionWorkspaceOutput, error) {
			sessionWsMu.RLock()
			h := sessionWsHandler
			sessionWsMu.RUnlock()
			action := strings.ToLower(strings.TrimSpace(in.Action))
			self := governance.SessionIDFromContext(ctx)
			out := sessionWorkspaceOutput{Action: action}
			if h == nil {
				out.Error = "per-session workspaces are not enabled in this host"
				return out, nil
			}
			if action != "status" && !h.ForkActive(self) {
				out.Message = "this conversation has no private workspace copy; everything already writes to the shared workspace"
				return out, nil
			}
			var res any
			var err error
			switch action {
			case "status":
				res = map[string]any{"in_fork": h.ForkActive(self)}
			case "diff":
				res, err = h.ForkDiff(ctx, self)
			case "merge":
				res, err = h.ForkMerge(ctx, self)
			case "discard":
				res, err = h.ForkDiscard(ctx, self)
			default:
				err = fmt.Errorf("unknown action %q (status|diff|merge|discard)", in.Action)
			}
			if err != nil {
				out.Error = err.Error()
				return out, nil
			}
			out.Success = true
			out.Result = res
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
