package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

// A team member runs inside its manager's tool call. When the member stops for something only the person can
// decide (an approval to make itself a tool, a question), the manager's turn goes on and ends, so nobody was
// left to resume the member: the pause was reported as "the task did not finish", and the approval in the queue
// pointed at a run nobody held.
//
// The pause is now filed as a pending run of its own kind (the member's conversation is what resumes), its card
// is shown under the manager's reply, and the person's decision is delivered back to the manager's conversation
// as a system record (subagent_resume.go).

// subagentBook is what the host keeps about members waiting for the person.
type subagentBook struct {
	mu      sync.Mutex
	cards   map[string][]ChatMessageDTO // manager conversation → cards not yet shown under a reply
	entries map[string]*subagentEntry   // approval id → how to settle the pause
}

type subagentEntry struct {
	release func()      // frees the member's conversation for the next hand-off
	timer   *time.Timer // the wait's end: unanswered, the pause counts as a refusal
}

func (b *subagentBook) add(parent, approvalID string, card ChatMessageDTO, e *subagentEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cards == nil {
		b.cards, b.entries = map[string][]ChatMessageDTO{}, map[string]*subagentEntry{}
	}
	b.cards[parent] = append(b.cards[parent], card)
	b.entries[approvalID] = e
}

// watch keeps the wait timer of a pause that has no card of its own to show (one adopted after a restart).
func (b *subagentBook) watch(approvalID string, timer *time.Timer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.cards, b.entries = map[string][]ChatMessageDTO{}, map[string]*subagentEntry{}
	}
	b.entries[approvalID] = &subagentEntry{release: func() {}, timer: timer}
}

func (b *subagentBook) takeCards(parent string) []ChatMessageDTO {
	b.mu.Lock()
	defer b.mu.Unlock()
	cards := b.cards[parent]
	delete(b.cards, parent)
	return cards
}

// detach removes a pause from the book without freeing the member, and returns what frees it (nil when the
// pause is not known: another process filed it, or it was settled already).
func (b *subagentBook) detach(approvalID string) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[approvalID]
	if e == nil {
		return nil
	}
	delete(b.entries, approvalID)
	if e.timer != nil {
		e.timer.Stop()
	}
	return e.release
}

// onSubagentPause files a member's stop at a decision. It runs inside the manager's tool call, before the
// manager has been told, so the pending run exists by the time anyone can see the card.
func (rt *Runtime) onSubagentPause(_ context.Context, p agent.SubagentPause) {
	a := p.Approval
	member := agent.MemberLabel(p.Member)
	run := pendingRunOf(p.ChildSession, "", a)
	run.ResumeKind, run.ParentSession, run.Member, run.HandoffID = agent.ResumeKindSubagent, p.ParentSession, member, p.HandoffID
	rt.pending.Set(run)

	card := rt.pendingCard(p.ParentSession, a)
	if card.Type == "approval" {
		card.Content = subagentCardText(member, a, card.Content)
	}
	timer := time.AfterFunc(agent.SubagentApprovalTTL, func() { rt.appService().expireSubagentPause(run.ApprovalID) })
	release := p.Release
	if release == nil {
		release = func() {}
	}
	rt.subagents.add(p.ParentSession, run.ApprovalID, card, &subagentEntry{release: release, timer: timer})
}

// takeSubagentCards returns the cards of members that stopped during the manager's turn, for the reply to carry.
// A card whose pause was decided in the meantime is dropped.
func (rt *Runtime) takeSubagentCards(sessionID string) []ChatMessageDTO {
	cards := rt.subagents.takeCards(sessionID)
	live := cards[:0]
	for _, c := range cards {
		if _, ok := rt.pending.Get(c.ApprovalID); ok {
			live = append(live, c)
		}
	}
	return live
}

// settleSubagentPause frees a member whose pause is over (decided, expired or abandoned).
func (rt *Runtime) settleSubagentPause(approvalID string) {
	if release := rt.subagents.detach(approvalID); release != nil {
		release()
	}
}

// subagentCardText says whose call this is. The engine's own wording only names the tool, and a call a member
// makes looks exactly like one the manager makes unless the card says so.
func subagentCardText(member string, a *agent.PendingApproval, said string) string {
	if agent.IsToolMakingCall(a.ToolName) {
		var args struct {
			ToolName    string `json:"tool_name"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal([]byte(a.Arguments), &args)
		return fmt.Sprintf("「%s」要给自己造一个工具「%s」：%s。批准前请看清代码和它要用的环境变量", member, args.ToolName, args.Description)
	}
	said = strings.TrimSpace(said)
	if said == "" || strings.HasPrefix(said, "等待审批") {
		return fmt.Sprintf("「%s」要执行 %s，等你批准", member, a.ToolName)
	}
	return fmt.Sprintf("「%s」：%s", member, said)
}

// expireSubagentPause refuses a pause nobody answered in time. It does nothing when the pause was decided first.
func (s *AppService) expireSubagentPause(approvalID string) {
	s.endSubagentPause(approvalID, "超时未处理", expiredSubagentText, agent.HandoffFailed, "超时没人批准，已按拒绝处理")
}

// endSubagentPause refuses a pause on the system's behalf (nobody decided it: the wait ran out, or the person
// stopped the task from the board): the approval is closed as refused, the member's turn is closed and the manager's
// conversation gets text. It does nothing, and says false, when the pause was decided first.
func (s *AppService) endSubagentPause(approvalID, reason string, text func(core.PendingRun) string, status, result string) bool {
	pr, ok := s.rt.pending.Take(approvalID)
	if !ok {
		return false
	}
	ctx := context.Background()
	if q := s.rt.Approvals(); q != nil {
		_ = q.Resolve(ctx, approvalID, false, reason, "system", &governance.ResumePayload{Approved: false})
	}
	s.rt.relay.MarkDecided(approvalID, false, "system")
	s.rt.relay.MarkCompleted(approvalID, map[string]any{"success": true})
	if s.eventsOn() {
		s.emit("approval:resolved", map[string]any{"approval_id": approvalID, "approved": false})
	}
	s.refuseSubagent(ctx, pr, text(pr), status, result)
	return true
}

func expiredSubagentText(pr core.PendingRun) string {
	minutes := int(agent.SubagentApprovalTTL / time.Minute)
	if pr.ToolName == "ask_user" {
		return fmt.Sprintf("「%s」问你的问题超过 %d 分钟没人回答，这项任务没有继续。需要的话请重新派活。", pr.Member, minutes)
	}
	return fmt.Sprintf("「%s」要执行的「%s」等你批准，超过 %d 分钟没人处理，已按拒绝处理，没有执行，这项任务没有做完。需要的话请重新派活。",
		pr.Member, pr.ToolName, minutes)
}
