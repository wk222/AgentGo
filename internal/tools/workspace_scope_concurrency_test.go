package tools

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"agentgo/internal/governance"

	einotool "github.com/cloudwego/eino/components/tool"
)

// One registry serves two projects at once. Each scoped invocation must create
// the file in its own project; using the registration-time root would send both
// to the active workspace.
func TestConcurrentWorkspaceWritesStayInTheirScopedProjects(t *testing.T) {
	active := t.TempDir()
	r := NewRegistry()
	if err := registerWorkspaceCodeTools(r, active); err != nil {
		t.Fatal(err)
	}
	base, ok := r.Get("create_workspace_file")
	if !ok {
		t.Fatal("create_workspace_file not registered")
	}
	inv, ok := base.(einotool.InvokableTool)
	if !ok {
		t.Fatal("create_workspace_file is not invokable")
	}

	rootA, rootB := t.TempDir(), t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, tc := range []struct {
		root, content string
	}{{rootA, "A"}, {rootB, "B"}} {
		wg.Add(1)
		go func(root, content string) {
			defer wg.Done()
			ctx := governance.WithWorkspaceRoot(context.Background(), root)
			args := `{"path":"parallel.txt","content":"` + content + `"}`
			if _, err := inv.InvokableRun(ctx, args); err != nil {
				errs <- err
			}
		}(tc.root, tc.content)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("create: %v", err)
	}

	for root, want := range map[string]string{rootA: "A", rootB: "B"} {
		b, err := os.ReadFile(filepath.Join(root, "parallel.txt"))
		if err != nil {
			t.Fatalf("read %s: %v", root, err)
		}
		if string(b) != want {
			t.Fatalf("%s contains %q, want %q", root, b, want)
		}
	}
	if _, err := os.Stat(filepath.Join(active, "parallel.txt")); !os.IsNotExist(err) {
		t.Fatalf("a scoped write leaked into the active workspace (err=%v)", err)
	}
}
