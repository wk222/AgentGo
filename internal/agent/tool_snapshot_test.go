package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

type stubTool struct{ name string }

func (s stubTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: s.name}, nil
}

func TestCodeModeInstructionOnlyWhenTheModeOffersIt(t *testing.T) {
	if got := codeModeInstruction([]einotool.BaseTool{stubTool{"read_workspace_file"}}); got != "" {
		t.Errorf("a mode without execute_code must say nothing: %q", got)
	}
	got := codeModeInstruction([]einotool.BaseTool{stubTool{"read_workspace_file"}, stubTool{tools.CodeModeTool}})
	if !strings.Contains(got, "execute_code") || !strings.Contains(got, "tools.list()") {
		t.Errorf("the instruction must name the tool and how a script discovers the others: %q", got)
	}
}

func TestToolSnapshotRecordsWhatTheRunOffered(t *testing.T) {
	dir := t.TempDir()
	r := &Runner{dataDir: dir}
	ctx := WithSessionID(context.Background(), "sess/1")

	r.writeToolSnapshot(ctx, SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}, "m",
		[]einotool.BaseTool{stubTool{"execute_bash"}}, []einotool.BaseTool{stubTool{"read_learned_neighbors"}})

	b, err := os.ReadFile(filepath.Join(dir, "tool-snapshots", "sess_1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ToolSnapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.SessionID != "sess/1" || snap.Model != "m" || len(snap.Tools) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	byName := map[string]ToolSnapshotRow{}
	for _, row := range snap.Tools {
		byName[row.Name] = row
	}
	bash, ok := byName["execute_bash"]
	if !ok || !bash.Offered || bash.Kind != "static" || bash.Risk != "CRITICAL" || bash.Surface != "hostShell" {
		t.Errorf("execute_bash row = %+v", bash)
	}
	held, ok := byName["read_learned_neighbors"]
	if !ok || held.Offered {
		t.Errorf("a tool behind tool_search must be recorded as not offered: %+v", held)
	}
}

func TestToolSnapshotFollowsTheSessionAndNeedsADataDir(t *testing.T) {
	dir := t.TempDir()
	// A context that carries no session is the desktop session, as everywhere else in the runtime.
	(&Runner{dataDir: dir}).writeToolSnapshot(context.Background(), SessionMode{}, "m", []einotool.BaseTool{stubTool{"execute_bash"}}, nil)
	if _, err := os.Stat(filepath.Join(dir, "tool-snapshots", "desktop.json")); err != nil {
		t.Errorf("a bare context is the desktop session: %v", err)
	}
	// A runner with no data dir writes nothing at all.
	(&Runner{}).writeToolSnapshot(WithSessionID(context.Background(), "s"), SessionMode{}, "m", []einotool.BaseTool{stubTool{"execute_bash"}}, nil)
}
