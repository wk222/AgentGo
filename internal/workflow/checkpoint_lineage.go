package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/compose"
)

// Checkpoint lineage: every pause of a run is kept as its own generation, so a
// run can be resumed from an earlier pause instead of only from its latest one
// (the idea is borrowed from tRPC-Agent-Go's Graph checkpoint lineage).
//
// The engine keeps one slot per run (`CheckpointID`) and overwrites it, so each
// pause is copied to `<id>:gen-<n>` before anything resumes, and an index of the
// pauses lives at `<id>:lineage`. Everything goes through the store's Get/Set, so
// it works with any compose.CheckPointStore, and the normal resume path is
// untouched: it still reads and writes the run's own slot.
type LineageEntry struct {
	Generation int `json:"generation"`
	// CheckPointID is this generation's own key; resuming from it loads that state.
	CheckPointID string `json:"checkpoint_id"`
	InterruptID  string `json:"interrupt_id"`
	Kind         string `json:"kind"`
	// Parent is the generation this branch was resumed from (0 = the run's own start).
	Parent    int   `json:"parent,omitempty"`
	CreatedAt int64 `json:"created_at"`
}

func lineageKey(checkPointID string) string { return checkPointID + ":lineage" }

func generationCheckpointID(checkPointID string, generation int) string {
	return fmt.Sprintf("%s:gen-%d", checkPointID, generation)
}

// LoadLineage returns the pauses recorded for a run's checkpoint, oldest first.
// A run that never paused has no lineage and no error.
func LoadLineage(ctx context.Context, store compose.CheckPointStore, checkPointID string) ([]LineageEntry, error) {
	if store == nil || strings.TrimSpace(checkPointID) == "" {
		return nil, nil
	}
	raw, ok, err := store.Get(ctx, lineageKey(checkPointID))
	if err != nil || !ok || len(raw) == 0 {
		return nil, err
	}
	var entries []LineageEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("checkpoint lineage of %s is unreadable: %w", checkPointID, err)
	}
	return entries, nil
}

// recordLineage copies the run's current checkpoint into the next generation.
// It is best effort: a run that pauses must stay paused even if the copy fails.
func recordLineage(ctx context.Context, store compose.CheckPointStore, checkPointID string, ie *InterruptError, parent int) error {
	if store == nil || ie == nil || strings.TrimSpace(checkPointID) == "" {
		return nil
	}
	payload, ok, err := store.Get(ctx, checkPointID)
	if err != nil {
		return err
	}
	if !ok || len(payload) == 0 {
		return nil
	}
	entries, err := LoadLineage(ctx, store, checkPointID)
	if err != nil {
		return err
	}
	generation := 1
	if n := len(entries); n > 0 {
		generation = entries[n-1].Generation + 1
	}
	genID := generationCheckpointID(checkPointID, generation)
	if err := store.Set(ctx, genID, payload); err != nil {
		return err
	}
	meta := MetaFromInterrupt(ie)
	entries = append(entries, LineageEntry{
		Generation:   generation,
		CheckPointID: genID,
		InterruptID:  meta.InterruptID,
		Kind:         string(meta.Kind),
		Parent:       parent,
		CreatedAt:    time.Now().Unix(),
	})
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return store.Set(ctx, lineageKey(checkPointID), raw)
}

// ResumeFromGeneration continues a run from an earlier pause. The run's own slot
// is where progress is written again, so the generation it came from stays as it
// was and can be travelled to a second time.
func ResumeFromGeneration(ctx context.Context, def Definition, rc RunContext, generation int, resumeData any) (string, error) {
	if rc.CheckPointStore == nil {
		return "", fmt.Errorf("checkpoint store required for resume")
	}
	base := strings.TrimSpace(rc.CheckPointID)
	if base == "" {
		wid := strings.TrimSpace(def.ID)
		if wid == "" {
			wid = def.Name
		}
		base = CheckpointID(wid, rc.RunID)
	}
	entries, err := LoadLineage(ctx, rc.CheckPointStore, base)
	if err != nil {
		return "", err
	}
	var entry *LineageEntry
	for i := range entries {
		if entries[i].Generation == generation {
			entry = &entries[i]
			break
		}
	}
	if entry == nil {
		return "", fmt.Errorf("generation %d is not in the lineage of %s (%d recorded)", generation, base, len(entries))
	}
	rc.lineageParent = generation
	return resumeFrom(ctx, def, rc, entry.InterruptID, resumeData, entry.CheckPointID, base)
}
