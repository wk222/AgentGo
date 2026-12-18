package bridge

import (
	"context"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

func TestMemberMadeToolCanBeListedAndDeletedButNothingElse(t *testing.T) {
	g := newMemberRig(t)
	id, _ := g.pause(t, memberToolArgs)
	g.s.rt.resumeFn = func(ctx context.Context, pr core.PendingRun, _ *governance.ResumePayload) (*agent.RunResult, error) {
		if _, err := g.reg.InvokeJSON(governance.WithSessionID(ctx, pr.SessionID), "create_tool", pr.Arguments); err != nil {
			return nil, err
		}
		return &agent.RunResult{Content: "造好了", UsedTools: true}, nil
	}
	if out := g.decide(id, true); out["success"] != true {
		t.Fatalf("approve: %+v", out)
	}

	listed, _ := g.s.ListMemberTools()["tools"].([]memberToolDTO)
	if len(listed) != 1 || listed[0].Name != "tmp_probe_pct" || listed[0].CreatedBy != "工程师" || len(listed[0].EnvVars) != 1 || listed[0].EnvVars[0] != "PROBE_KEY" {
		t.Fatalf("the member's tool must be listed with who made it and what it reads: %+v", listed)
	}

	if out := g.s.DeleteUserCreatedTool("execute_bash"); out["success"] != false {
		t.Errorf("a built-in must be refused: %+v", out)
	}
	if out := g.s.DeleteUserCreatedTool("tmp_probe_pct"); out["success"] != true {
		t.Fatalf("delete: %+v", out)
	}
	if g.reg.IsDynamicCompiled("tmp_probe_pct") {
		t.Error("the deleted tool must be gone from the registry")
	}
	if left, _ := g.s.ListMemberTools()["tools"].([]memberToolDTO); len(left) != 0 {
		t.Errorf("the deleted tool must be gone from the list: %+v", left)
	}
	if out := g.s.DeleteUserCreatedTool("tmp_probe_pct"); out["success"] != false {
		t.Errorf("deleting it again is an error: %+v", out)
	}
}

// The manager's own hand-off needs approving too (balanced mode). The member then stops during the manager's
// RESUMED turn, and its card must come out with that turn's reply, or the person never sees what to decide.
func TestMemberCardRidesTheReplyOfAResumedManagerTurn(t *testing.T) {
	g := newMemberRig(t)
	id, _ := g.pause(t, memberToolArgs)

	msgs := g.s.afterResume("mgr-approval", core.PendingRun{SessionID: g.parent}, &agent.RunResult{Content: "已派给工程师"})
	if len(msgs) != 2 || msgs[1].Type != "approval" || msgs[1].ApprovalID != id || msgs[1].Status != "pending" {
		t.Fatalf("the resumed reply must carry the member's pending card: %+v", msgs)
	}
	stored, err := g.s.rt.Sessions().GetMessages(context.Background(), g.parent, 20)
	if err != nil {
		t.Fatal(err)
	}
	var persisted bool
	for _, m := range stored {
		persisted = persisted || m.Type == "approval"
	}
	if !persisted {
		t.Error("the card must be stored with the conversation, or a reload loses it")
	}
	if again := g.s.afterResume("x", core.PendingRun{SessionID: g.parent}, &agent.RunResult{Content: "好"}); len(again) != 1 {
		t.Errorf("a card is shown once: %+v", again)
	}
}