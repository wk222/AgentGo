package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	einotool "github.com/cloudwego/eino/components/tool"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// A tool snapshot is what one run actually put in front of the model, next to the
// facts the policy knows about each tool. "Why did the model never call X" and
// "was X held for approval because of its risk or because of the mode" are
// questions that otherwise have to be answered by reading three tables and
// guessing which one applied; the snapshot writes the answer down as it was.
//
// It is written per session and overwritten every turn, so it always describes
// the run as it stands, and it never fails a run: a snapshot that cannot be
// written is a missing diagnostic, not a broken turn.

// ToolSnapshotRow is one tool the run could reach.
type ToolSnapshotRow struct {
	Name string `json:"name"`
	// Kind is "static" (declared with the program) or "dynamic" (registered at runtime).
	Kind string `json:"kind"`
	// Offered is true when the tool is in the list the model is sent; false means
	// it is held behind tool_search and the model only reaches it by searching.
	Offered bool `json:"offered"`
	// Risk, Surface, Mutating and Source are the policy's own facts about the tool.
	Risk     string `json:"risk"`
	Surface  string `json:"surface"`
	Mutating bool   `json:"mutating,omitempty"`
	Source   string `json:"source,omitempty"`
}

// ToolSnapshot is one run's tool set.
type ToolSnapshot struct {
	SessionID string            `json:"session_id"`
	Profile   string            `json:"profile"`
	Canvas    string            `json:"canvas"`
	Model     string            `json:"model"`
	WrittenAt time.Time         `json:"written_at"`
	Tools     []ToolSnapshotRow `json:"tools"`
}

// writeToolSnapshot records what this turn offered and what it held back. A
// runner without a data dir or a session (tests, a bare rig) writes nothing.
func (r *Runner) writeToolSnapshot(ctx context.Context, sm SessionMode, modelName string, offered, heldBack []einotool.BaseTool) {
	if r == nil || strings.TrimSpace(r.dataDir) == "" {
		return
	}
	sessionID := strings.TrimSpace(SessionIDFromContext(ctx))
	if sessionID == "" {
		return
	}
	snap := ToolSnapshot{
		SessionID: sessionID,
		Profile:   string(sm.Profile),
		Canvas:    string(sm.Canvas),
		Model:     modelName,
		WrittenAt: time.Now(),
	}
	decl := tools.DeclarationsFromContext(ctx)
	seen := map[string]bool{}
	add := func(list []einotool.BaseTool, isOffered bool) {
		for _, t := range list {
			info, err := t.Info(ctx)
			if err != nil || info == nil || info.Name == "" || seen[info.Name] {
				continue
			}
			seen[info.Name] = true
			row := ToolSnapshotRow{
				Name:    info.Name,
				Kind:    "dynamic",
				Offered: isOffered,
				Risk:    string(governance.StaticRiskIn(decl.Traits, info.Name)),
				Surface: string(governance.SurfaceOfIn(decl.Traits, info.Name)),
			}
			if decl.IsStatic(info.Name) {
				row.Kind = "static"
			}
			if tr, ok := decl.Traits.Of(info.Name); ok {
				row.Mutating = tr.Mutating
				row.Source = tr.Source
			}
			snap.Tools = append(snap.Tools, row)
		}
	}
	add(offered, true)
	add(heldBack, false)
	sort.Slice(snap.Tools, func(i, j int) bool { return snap.Tools[i].Name < snap.Tools[j].Name })

	dir := filepath.Join(r.dataDir, "tool-snapshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, snapshotFileName(sessionID)), b, 0o600)
}

// snapshotFileName keeps a session id usable as a file name whatever it contains.
func snapshotFileName(sessionID string) string {
	var b strings.Builder
	for _, r := range sessionID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String() + ".json"
}
