package userhooks

import (
	"context"
	"path/filepath"
	"testing"
)

func TestExtraHooksLifecycle(t *testing.T) {
	cfg, probs, err := Parse([]byte(`{
		"hooks": {
			"PreToolUse": [{"matcher": "execute_bash", "hooks": [{"type": "command", "command": "exit 2"}]}]
		}
	}`))
	if err != nil || len(probs) > 0 {
		t.Fatalf("parse failed: err=%v probs=%+v", err, probs)
	}

	e := New(Options{Path: filepath.Join(t.TempDir(), "hooks.json")})
	if e.Has(PreToolUse) {
		t.Fatalf("expected no hooks before SetExtraHooks")
	}

	e.SetExtraHooks(Merge(cfg))
	if !e.Has(PreToolUse) {
		t.Fatalf("expected Has(PreToolUse) after SetExtraHooks")
	}
	st := e.Status()
	if st.Total != 1 || st.Counts[PreToolUse] != 1 {
		t.Fatalf("unexpected status with extra hook: %+v", st)
	}

	out := e.Fire(context.Background(), Event{
		Name:     PreToolUse,
		ToolName: "execute_bash",
		Cwd:      t.TempDir(),
	})
	if !out.Blocked {
		t.Fatalf("expected extra hook to block call, got %+v", out)
	}

	e.SetExtraHooks(Config{})
	if e.Has(PreToolUse) {
		t.Fatalf("expected extra hooks cleared after reset")
	}
}
