package tools

import (
	"context"
	"strings"

	"agentgo/internal/governance"
)

// Per-session workspace override.
//
// Tools resolve workspace-relative paths against the root captured at
// registration time, which is the runtime-global shared workspace. When a
// session runs in a private copy-on-write fork (see internal/workspace/cow.go),
// the runner threads the fork directory through the run context and every
// workspace tool transparently operates inside the fork instead — the agent
// cannot tell the difference, and parallel sessions never see each other's
// half-finished edits.

type sessionWorkspaceKey struct{}

// WithSessionWorkspace returns a context that makes workspace tools resolve
// paths inside root instead of the shared workspace.
func WithSessionWorkspace(ctx context.Context, root string) context.Context {
	if strings.TrimSpace(root) == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionWorkspaceKey{}, root)
}

// SessionWorkspaceFrom extracts a per-session workspace override, if any.
func SessionWorkspaceFrom(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	root, ok := ctx.Value(sessionWorkspaceKey{}).(string)
	if !ok || strings.TrimSpace(root) == "" {
		return "", false
	}
	return root, true
}

// workspaceRootFor returns the root workspace tools should use for this call:
// the per-session COW fork when present, then the project scoped to this run,
// then the registration-time root. The fork wins because it is the session's
// isolated copy of that project.
func workspaceRootFor(ctx context.Context, fallback string) string {
	if root, ok := SessionWorkspaceFrom(ctx); ok {
		return root
	}
	if root, ok := governance.WorkspaceRootFromContext(ctx); ok {
		return root
	}
	return fallback
}
