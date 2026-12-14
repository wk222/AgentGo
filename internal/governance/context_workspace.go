package governance

import (
	"context"

	"agentgo/internal/workspace"
)

// WithWorkspaceRoot scopes the governed workspace for one run. The policy a
// middleware was built with carries the workspace that was active then; a run
// started for another project threads that project's root through its context
// instead, so path policy, approval binding, execution counters, grants and
// audit records all use the folder the tools will actually touch.
//
// An empty root leaves the policy default in place.
func WithWorkspaceRoot(ctx context.Context, root string) context.Context {
	return workspace.WithWorkspaceRoot(ctx, root)
}

// WorkspaceRootFromContext reports the run-scoped workspace root, if any.
func WorkspaceRootFromContext(ctx context.Context) (string, bool) {
	return workspace.WorkspaceRootFromContext(ctx)
}

// workspaceRoot is the root this call is governed under: the run scope wins
// over the middleware's policy.
func (m *GovernanceMiddleware) workspaceRoot(ctx context.Context) string {
	if root, ok := WorkspaceRootFromContext(ctx); ok {
		return root
	}
	if m == nil {
		return ""
	}
	return m.policy.WorkspaceRoot
}

// policyForCall is the middleware policy with its workspace root replaced by
// the run scope. Admission persists this snapshot with the execution, so the
// approval is later consumed against the same root it was granted for.
func (m *GovernanceMiddleware) policyForCall(ctx context.Context) Policy {
	p := m.policy
	if root, ok := WorkspaceRootFromContext(ctx); ok {
		p.WorkspaceRoot = root
	}
	return p
}
