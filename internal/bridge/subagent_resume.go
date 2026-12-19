package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/engine"
)

// appService is the service work that outlives a call (a timer) reports through.
func (rt *Runtime) appService() *AppService {
	if s := rt.svc.Load(); s != nil {
		return s
	}
	return &AppService{rt: rt}
}

// runSubagentResume carries out the person's decision on a member's pause: a yes continues the member's own
// conversation to its end, a no closes it. Either way the manager's conversation gets the outcome.
func (s *AppService) runSubagentResume(ctx context.Context, out map[string]any, cont *resumeContinuation) map[string]any {
	pr := cont.pr
	if !cont.approve {
		text := fmt.Sprintf("你拒绝了「%s」要执行的「%s」，这项任务没有继续。", pr.Member, pr.ToolName)
		if n := strings.TrimSpace(cont.note); n != "" {
			text += "你的理由：" + n
		}
		s.refuseSubagent(ctx, pr, text, agent.HandoffCanceled, "用户拒绝了："+pr.ToolName)
		return out
	}
	if waited := time.Since(time.Unix(pr.CreatedAt, 0)); pr.CreatedAt > 0 && waited > agent.SubagentApprovalTTL {
		// The timer that refuses an old pause is lost with a restart; a decision this late is not honoured either.
		s.refuseSubagent(ctx, pr, expiredSubagentText(pr), agent.HandoffFailed, "超时没人批准，已按拒绝处理")
		out["resume_error"] = "这项等待已经超时，操作没有执行"
		return out
	}
	rctx, cancel := context.WithTimeout(ctx, engineRunTimeout)
	defer cancel()
	rctx, untrack := agent.TrackMemberRun(rctx, pr.HandoffID)
	defer untrack()
	rctx = s.rt.AgentRunner().ResumedMemberContext(rctx, pr.ParentSession, pr.Member)
	log.Printf("[subagent] approved: member=%s tool=%s session=%s, resuming", pr.Member, pr.ToolName, pr.SessionID)
	res, err := guardedResume(func() (*agent.RunResult, error) { return s.rt.resumeAgent(rctx, pr, cont.resume) })
	if err == nil && res == nil {
		err = errors.New("恢复没有返回结果")
	}
	if agent.MemberRunCanceled(rctx) {
		res, err = nil, agent.ErrMemberCanceled
	}
	log.Printf("[subagent] resumed: member=%s session=%s err=%v", pr.Member, pr.SessionID, err)
	if err != nil {
		out["resume_error"] = err.Error()
	}
	s.deliverSubagentLeg(ctx, pr, res, err)
	return out
}

// guardedResume runs a member's resume and turns a panic into an error. The generic resume goroutine only logs a
// panic; for a member that would leave the manager waiting for a report that never comes and the board record
// "waiting" for good.
func guardedResume(run func() (*agent.RunResult, error)) (res *agent.RunResult, err error) {
	defer func() {
		if p := recover(); p != nil {
			res, err = nil, fmt.Errorf("恢复时崩溃：%v", p)
		}
	}()
	return run()
}

// answerSubagentQuestion resumes a member that asked the person a question, with the answer.
func (s *AppService) answerSubagentQuestion(ctx context.Context, p core.PendingRun, answerJSON string) map[string]any {
	pr, ok := s.rt.pending.Take(p.ApprovalID)
	if !ok {
		return map[string]any{"success": false, "error": "这个提问已经被处理了"}
	}
	runner := s.rt.AgentRunner()
	if runner == nil {
		return map[string]any{"success": false, "error": "runner unavailable"}
	}
	rctx, cancel := context.WithTimeout(ctx, engineRunTimeout)
	defer cancel()
	rctx, untrack := agent.TrackMemberRun(rctx, pr.HandoffID)
	defer untrack()
	rctx = runner.ResumedMemberContext(rctx, pr.ParentSession, pr.Member)
	res, err := guardedResume(func() (*agent.RunResult, error) {
		return runner.ResumeInterrupt(rctx, s.rt.AgentLLMSettings(), pr.SessionID, pr.InterruptID, answerJSON)
	})
	if agent.MemberRunCanceled(rctx) {
		res, err = nil, agent.ErrMemberCanceled
	}
	s.deliverSubagentLeg(ctx, pr, res, err)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "content": ""}
}

// refuseSubagent ends a pause without running anything: the member's turn is closed and its conversation freed.
func (s *AppService) refuseSubagent(ctx context.Context, pr core.PendingRun, text, status, result string) {
	if runner := s.rt.AgentRunner(); runner != nil {
		runner.EndPausedTurn(pr.SessionID)
	}
	s.rt.settleSubagentPause(pr.ApprovalID)
	s.deliverSubagent(ctx, pr, text, status, result, nil)
}

// deliverSubagentLeg turns what the resumed member produced into the manager's record: the finished report, a
// failure, or (when the member stopped again) a new card.
func (s *AppService) deliverSubagentLeg(ctx context.Context, pr core.PendingRun, res *agent.RunResult, err error) {
	member := pr.Member
	if err != nil {
		if runner := s.rt.AgentRunner(); runner != nil {
			runner.EndPausedTurn(pr.SessionID)
		}
		s.rt.settleSubagentPause(pr.ApprovalID)
		if errors.Is(err, agent.ErrMemberCanceled) {
			s.deliverSubagent(ctx, pr, canceledLegText(member), agent.HandoffCanceled, canceledOnBoardResult, nil)
			return
		}
		s.deliverSubagent(ctx, pr, fmt.Sprintf("「%s」获批后继续时出错，这项任务没有做完：%v", member, err), agent.HandoffFailed, err.Error(), nil)
		return
	}
	if res.PendingApproval != nil {
		// The member went on and stopped again: the same conversation, the same board record, a new pause. It
		// keeps the member's conversation, which the old pause was holding.
		release := s.rt.subagents.detach(pr.ApprovalID)
		pause := agent.SubagentPause{
			ParentSession: pr.ParentSession, ChildSession: pr.SessionID, Member: agent.SubagentDef{Name: member},
			HandoffID: pr.HandoffID, Approval: res.PendingApproval, Release: release,
		}
		s.rt.onSubagentPause(ctx, pause)
		text := fmt.Sprintf("「%s」这一步做完了，接着又停在一项需要你决定的地方（见下面的卡片）。", member)
		s.deliverSubagent(ctx, pr, text, agent.HandoffWaiting, agent.SubagentWaitingNote(pause), s.rt.takeSubagentCards(pr.ParentSession))
		return
	}
	s.rt.settleSubagentPause(pr.ApprovalID)
	report := agent.SubagentOutcomeReport(res)
	s.deliverSubagent(ctx, pr, fmt.Sprintf("「%s」获批后接着做完了，他的汇报：\n%s", member, report), agent.HandoffDone, report, nil)
}

// deliverSubagent closes (or updates) the board record, writes the outcome into the manager's conversation as a
// system record (the manager reads it on its next turn), and tells the screen. cards are new pauses to show.
func (s *AppService) deliverSubagent(ctx context.Context, pr core.PendingRun, text, status, result string, cards []ChatMessageDTO) {
	if runner := s.rt.AgentRunner(); runner != nil && pr.HandoffID != "" {
		if store := runner.TeamStore(); store != nil {
			_ = store.FinishHandoff(context.WithoutCancel(ctx), pr.HandoffID, status, result)
		}
	}
	if parent := pr.ParentSession; parent != "" {
		meta := map[string]any{"source": "subagent", "member": pr.Member, "handoff_id": pr.HandoffID}
		s.tellManager(ctx, parent, text, meta, cards)
	}
	// A task of a task graph: what depended on it may be ready now (or can never be).
	if runner := s.rt.AgentRunner(); runner != nil {
		if runID := runner.RunOfHandoff(ctx, pr.HandoffID); runID != "" {
			runner.ContinueGraph(runID)
		}
	}
}

// tellManager writes a system record into the manager's conversation (it reads it on its next turn) and tells the
// screen; cards are new pauses to show.
func (s *AppService) tellManager(ctx context.Context, parent, text string, meta map[string]any, cards []ChatMessageDTO) {
	transcriptOf(s.rt).NoteAs(parent, "system", text, meta)
	for _, c := range cards {
		s.persistResumedMessage(parent, c)
	}
	live, finish := s.subagentRun(ctx, parent)
	live.Status("resumed", nil)
	msgs := append([]engine.Message{{Role: "system", Type: "text", Content: core.SystemNotePrefix + text}}, toEngineMessages(cards)...)
	finish(engine.RunResult{Messages: msgs, Pending: len(cards) > 0, DoneExtra: map[string]any{"resume": true}})
}

// subagentRun is the event stream the screen follows for this outcome: the manager's own run when the log shows
// it paused (so it is closed with this), else a run of its own that is not logged.
func (s *AppService) subagentRun(ctx context.Context, parent string) (engine.Emitter, func(engine.RunResult)) {
	runID := core.AwaitingRunID(ctx, s.rt.Sessions(), core.PendingRun{SessionID: parent})
	sink := s.wailsSink()
	logged := runID != ""
	if logged {
		sink = s.logRunEvents(parent, sink)
	} else {
		runID = s.rt.engineRouter.NewRunID()
	}
	em, end := engine.ResumeEmitter(sink, runID, parent, EinoEngineID)
	return em, func(res engine.RunResult) {
		if logged {
			s.commitRunWith(parent, runID, res, map[string]any{"resolution": "subagent"})
		}
		end(res)
	}
}
