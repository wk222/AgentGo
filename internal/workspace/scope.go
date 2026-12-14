package workspace

import (
	"context"
	"strings"
)

// workspaceRootKey carries the folder one run is scoped to. It lives here, in the foundation
// package every layer may import, so the run scope can be read without reaching up into
// governance; governance.WithWorkspaceRoot writes and reads the same value.
type workspaceRootKey struct{}

// WithWorkspaceRoot scopes the workspace for one run. The policy a middleware was built with
// carries the workspace that was active then; a run started for another project threads that
// project's root through its context instead, so path policy, approval binding, execution
// counters, grants and audit records all use the folder the tools will actually touch.
//
// An empty root leaves the policy default in place.
func WithWorkspaceRoot(ctx context.Context, root string) context.Context {
	root = strings.TrimSpace(root)
	if root == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, workspaceRootKey{}, root)
}

// WorkspaceRootFromContext reports the run-scoped workspace root, if any.
func WorkspaceRootFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	root, ok := ctx.Value(workspaceRootKey{}).(string)
	return root, ok && root != ""
}
