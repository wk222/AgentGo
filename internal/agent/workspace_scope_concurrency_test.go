package agent

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentgo/internal/governance"

	backgroundshell "github.com/cloudwego/eino/adk/backgroundtask/shell"
)

// Two runs for different projects share one shell and one runner. Each command
// must start in its own scoped directory; a global "active workspace" read here
// would make both observe the same cwd.
func TestConcurrentBackgroundCommandsUseTheirScopedProjectRoots(t *testing.T) {
	active := t.TempDir()
	rootA := t.TempDir()
	rootB := t.TempDir()
	shell := NewOSRecoverableShell(active)

	type result struct {
		root string
		out  string
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, tc := range []struct {
		id   string
		root string
	}{{"a", rootA}, {"b", rootB}} {
		wg.Add(1)
		go func(id, root string) {
			defer wg.Done()
			ctx := governance.WithWorkspaceRoot(context.Background(), root)
			run, err := shell.StartCommand(ctx, &backgroundshell.StartCommandRequest{TaskID: id, Command: "cd"})
			if err != nil {
				results <- result{root: root, err: err}
				return
			}
			waitCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			out, err := run.Wait(waitCtx)
			if err != nil {
				results <- result{root: root, err: err}
				return
			}
			results <- result{root: root, out: strings.TrimSpace(string(out.Data))}
		}(tc.id, tc.root)
	}
	wg.Wait()
	close(results)

	for res := range results {
		if res.err != nil {
			t.Fatalf("command in %s: %v", res.root, res.err)
		}
		if !sameScopedDir(res.out, res.root) {
			t.Fatalf("cwd = %q, want %q", res.out, res.root)
		}
	}
}

func sameScopedDir(a, b string) bool {
	ca, errA := filepath.EvalSymlinks(strings.TrimSpace(a))
	cb, errB := filepath.EvalSymlinks(strings.TrimSpace(b))
	if errA == nil && errB == nil {
		a, b = ca, cb
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// The policy copied for a run carries that run's root, while the shared runner
// policy stays on the active workspace.
func TestConcurrentPolicyCopiesDoNotLeakWorkspaceRoots(t *testing.T) {
	r := &Runner{}
	r.policy.WorkspaceRoot = "/active"

	var wg sync.WaitGroup
	for _, root := range []string{"/project-a", "/project-b"} {
		wg.Add(1)
		go func(root string) {
			defer wg.Done()
			ctx := governance.WithWorkspaceRoot(context.Background(), root)
			p := r.effectivePolicyForCtx(ctx)
			if p.WorkspaceRoot != root {
				t.Errorf("policy root = %q, want %q", p.WorkspaceRoot, root)
			}
		}(root)
	}
	wg.Wait()
	if r.policy.WorkspaceRoot != "/active" {
		t.Fatalf("shared policy mutated to %q", r.policy.WorkspaceRoot)
	}
}
