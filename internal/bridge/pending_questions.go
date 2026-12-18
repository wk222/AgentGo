package bridge

import (
	"context"
	"fmt"
	"strings"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/engine"
	"agentgo/internal/interactive"
)

// PendingQuestionDTO is an ask_user pause that nobody has answered yet. It
// lives in the pending-run store (and survives a restart), not in the approval
// queue, so ListPendingApprovals does not show it even though it blocks a
// workspace switch exactly like an approval does.
type PendingQuestionDTO struct {
	ID        string
	SessionID string
	Prompt    string // the question, when this process still has it; else the user's request
}

func isQuestionRun(p core.PendingRun) bool { return p.ToolName == "ask_user" }

// ListPendingQuestions lists the unanswered ask_user pauses.
func (s *AppService) ListPendingQuestions() []PendingQuestionDTO {
	var out []PendingQuestionDTO
	for _, p := range s.rt.pending.Snapshot() {
		if !isQuestionRun(p) {
			continue
		}
		q := PendingQuestionDTO{ID: p.ApprovalID, SessionID: p.SessionID, Prompt: strings.TrimSpace(p.UserText)}
		if p.ParentSession != "" {
			q.SessionID = p.ParentSession // the person answers in the manager's conversation, not the member's
		}
		for _, id := range []string{p.ApprovalID, p.InterruptID} {
			if pl, ok := interactive.Get(id); ok && strings.TrimSpace(pl.Prompt) != "" {
				q.Prompt = strings.TrimSpace(pl.Prompt)
				break
			}
		}
		out = append(out, q)
	}
	return out
}

// DiscardPendingQuestion drops an unanswered question without resuming its
// run, closing the run in the log so it does not stay "awaiting" forever.
func (s *AppService) DiscardPendingQuestion(id string) bool {
	p, ok := s.rt.pending.Take(id)
	if !ok || !isQuestionRun(p) {
		if ok {
			s.rt.pending.Set(p) // not ours: put it back untouched
		}
		return false
	}
	if p.ResumeKind == agent.ResumeKindSubagent {
		s.refuseSubagent(context.Background(), p, fmt.Sprintf("你放弃了「%s」的提问，这项任务没有继续。", p.Member), agent.HandoffCanceled, "用户放弃了提问")
		return true
	}
	runID := core.AwaitingRunID(context.Background(), s.rt.Sessions(), p)
	s.commitRunWith(p.SessionID, runID, engine.RunResult{}, map[string]any{"resolution": "discarded"})
	// The paused turn will never resume: lines waiting for its end can be written.
	if runner := s.rt.AgentRunner(); runner != nil {
		runner.EndPausedTurn(p.SessionID)
	}
	return true
}
