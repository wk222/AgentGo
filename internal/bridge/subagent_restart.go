package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

// A restart takes the host's memory of a waiting member (its conversation lease, its card, its timer) but not the
// pending run, which is durable and which core.Recovery adopts. reconcileMemberPauses makes the team board and the
// timers agree with what survived: a member still waiting for the person gets its timer back, and a board record
// that says "waiting" while nothing can answer it is closed as failed instead of staying on the board for good.

const orphanedPauseReason = "服务重启后待批上下文丢失"

// reconcileMemberPauses runs once at startup, after recovery adopted the pending runs and the team store exists.
func (rt *Runtime) reconcileMemberPauses(ctx context.Context, store *agent.TeamStore) (orphaned, kept int) {
	held := map[string]bool{}
	for _, pr := range rt.pending.Snapshot() {
		if pr.ResumeKind != agent.ResumeKindSubagent {
			continue
		}
		held[pr.HandoffID] = true
		rt.armSubagentExpiry(pr)
		rt.ensureMemberCard(ctx, pr)
		kept++
	}
	if store == nil {
		return 0, kept
	}
	waiting, err := store.WaitingHandoffs(ctx)
	if err != nil {
		log.Printf("[subagent] list waiting hand-offs: %v", err)
		return 0, kept
	}
	for _, h := range waiting {
		if held[h.ID] {
			continue
		}
		if err := store.FinishHandoff(ctx, h.ID, agent.HandoffFailed, orphanedPauseReason); err != nil {
			log.Printf("[subagent] close orphaned hand-off %s: %v", h.ID, err)
			continue
		}
		rt.settleDeadCards(ctx, h.SessionID)
		transcriptOf(rt).NoteAs(h.SessionID, "system",
			fmt.Sprintf("「%s」的任务「%s」停在等你批准的地方，但服务重启后这项待批已经丢失，任务没有做完，也没有执行任何操作。需要的话请重新派活。", h.AgentName, h.Title),
			map[string]any{"source": "subagent", "member": h.AgentName, "handoff_id": h.ID})
		orphaned++
	}
	if orphaned+kept > 0 {
		log.Printf("[subagent] after restart: %d waiting member(s) kept, %d orphaned hand-off(s) closed", kept, orphaned)
	}
	return orphaned, kept
}

// settleDeadCards refuses the approvals a conversation still shows as pending but that nothing holds any more, so
// their cards stop offering a decision nobody can carry out (a click would only fail).
func (rt *Runtime) settleDeadCards(ctx context.Context, sessionID string) {
	queue := rt.Approvals()
	if queue == nil || rt.Sessions() == nil {
		return
	}
	msgs, err := rt.Sessions().GetMessages(ctx, sessionID, 1000)
	if err != nil {
		log.Printf("[subagent] read %s for dead cards: %v", sessionID, err)
		return
	}
	for _, m := range msgs {
		if m.Type != "approval" {
			continue
		}
		var meta struct {
			ApprovalID string `json:"approval_id"`
		}
		if json.Unmarshal([]byte(m.MetaJSON), &meta) != nil || meta.ApprovalID == "" {
			continue
		}
		if _, held := rt.pending.Get(meta.ApprovalID); held {
			continue
		}
		if req, err := queue.GetRequest(ctx, meta.ApprovalID); err != nil || req == nil || req.Status != "pending" {
			continue
		}
		if err := queue.Resolve(ctx, meta.ApprovalID, false, "recovery: "+orphanedPauseReason, "system", &governance.ResumePayload{}); err != nil {
			log.Printf("[subagent] refuse dead approval %s: %v", meta.ApprovalID, err)
		}
	}
}

// ensureMemberCard puts the pause's card into the manager's conversation when it is not there. The card is stored
// with the manager's reply, which is written after the pause is filed; a stop in between leaves a pause nobody can
// see, and the person could only watch it run out.
func (rt *Runtime) ensureMemberCard(ctx context.Context, pr core.PendingRun) {
	if pr.ParentSession == "" || rt.Sessions() == nil {
		return
	}
	msgs, err := rt.Sessions().GetMessages(ctx, pr.ParentSession, 1000)
	if err != nil {
		log.Printf("[subagent] read %s for the card of %s: %v", pr.ParentSession, pr.ApprovalID, err)
		return
	}
	for _, m := range msgs {
		if m.Type == "approval" && strings.Contains(m.MetaJSON, strconv.Quote(pr.ApprovalID)) {
			return
		}
	}
	text := subagentCardText(pr.Member, &agent.PendingApproval{ToolName: pr.ToolName, Arguments: pr.Arguments}, "")
	meta := map[string]any{"approval_id": pr.ApprovalID, "tool_name": pr.ToolName, "arguments": pr.Arguments, "status": "pending"}
	if _, err := rt.Sessions().AppendMessage(ctx, pr.ParentSession, "assistant", text, "approval", meta); err != nil {
		log.Printf("[subagent] restore the card of %s: %v", pr.ApprovalID, err)
	}
}

// armSubagentExpiry starts the wait timer of a pause that survived a restart, for what is left of the wait. One
// that has already waited too long is refused right away.
func (rt *Runtime) armSubagentExpiry(pr core.PendingRun) {
	left := agent.SubagentApprovalTTL
	if pr.CreatedAt > 0 {
		left -= time.Since(time.Unix(pr.CreatedAt, 0))
	}
	if left < 0 {
		left = 0
	}
	id := pr.ApprovalID
	rt.subagents.watch(id, time.AfterFunc(left, func() { rt.appService().expireSubagentPause(id) }))
}
