package bridge

import (
	"context"
	"testing"

	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/workspace"
)

// A turn scoped to another project must not take a checkpoint of the active
// workspace or enable the turn-net approval exemption on that unrelated snapshot.
func TestACrossProjectTurnDoesNotCheckpointTheActiveWorkspace(t *testing.T) {
	s, sid, active := newCheckpointRig(t)
	other := t.TempDir()
	ctx := governance.WithWorkspaceRoot(context.Background(), other)

	ctx, req := s.rt.beginTurnCheckpoint(ctx, engine.RunRequest{SessionID: sid, Input: "edit elsewhere"})
	if governance.TurnNetCovered(ctx) {
		t.Fatal("turn-net was enabled by a checkpoint of the wrong workspace")
	}
	if len(req.StartedExtra) != 0 {
		t.Fatalf("a checkpoint id was attached for another project: %v", req.StartedExtra)
	}
	if list := s.ListTurnCheckpoints(sid); len(list["checkpoints"].([]workspace.CheckpointInfo)) != 0 {
		t.Fatalf("the active workspace gained a checkpoint for a cross-project turn: %v", list)
	}

	// The active project still checkpoints normally.
	ctx = governance.WithWorkspaceRoot(context.Background(), active)
	ctx, req = s.rt.beginTurnCheckpoint(ctx, engine.RunRequest{SessionID: sid, Input: "edit here"})
	if !governance.TurnNetCovered(ctx) {
		t.Fatal("the active project's own turn was not covered by its checkpoint")
	}
	if req.StartedExtra["checkpoint_id"] == nil {
		t.Fatalf("the active turn has no checkpoint id: %v", req.StartedExtra)
	}
}
