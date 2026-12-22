package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// RunSubagentProfile runs a sub-task with an optional registered profile (role/system prompt).
func (r *Runner) RunSubagentProfile(ctx context.Context, cfg LLMSettings, sessionID string, profile SubagentDef, task string) (string, error) {
	out, _, err := r.runSubagent(ctx, cfg, sessionID, profile, task, "")
	return out, err
}

// runSubagent is RunSubagentProfile that also says when the member stopped for the person. A member that stops
// at an approval or a question is not done: with a host hook the pause is filed (so the person's answer resumes
// the member) and the manager reads a structured report; the member keeps its conversation until the pause is
// settled. handoffID is the team-board record of the task, when there is one.
func (r *Runner) runSubagent(ctx context.Context, cfg LLMSettings, sessionID string, profile SubagentDef, task, handoffID string) (string, *SubagentPause, error) {
	out, pause, _, err := r.runSubagentFull(ctx, cfg, sessionID, profile, task, handoffID)
	return out, pause, err
}

// runSubagentFull is runSubagent that also says when the member stopped for the person with no host to file the
// pause (unfinished): its report then only describes the stop, and a caller that needs the member's result (a task
// graph) must not take it for one.
func (r *Runner) runSubagentFull(ctx context.Context, cfg LLMSettings, sessionID string, profile SubagentDef, task, handoffID string) (out string, pause *SubagentPause, unfinished bool, err error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return "", nil, false, fmt.Errorf("empty subagent task")
	}
	var prompt string
	if profile.Scripted() {
		if prompt, err = scriptedMemberPrompt(profile, task); err != nil {
			return "", nil, false, err
		}
	} else {
		prompt = subagentPrompt(profile, joinContext(r.memberProjectContext(ctx, sessionID, profile.ID), r.memberMailContext(ctx, sessionID, profile)), task)
	}
	if hint := strings.TrimSpace(profile.ModelHint); hint != "" && cfg.Model == "" {
		cfg.Model = hint
	}
	base := sessionID + ":sub"
	if profile.Name != "" {
		base += ":" + profile.Name
	}
	sid, release := leaseSubagentSession(base)
	paused := false
	defer func() {
		if !paused {
			release()
		}
	}()
	ctx, untrack := TrackMemberRun(ctx, handoffID)
	defer untrack()
	prev, _ := memberFrom(ctx)
	ctx = withMember(ctx, memberIdentity{Parent: sessionID, ID: profile.ID, Name: profile.Name, Chain: append(append([]string(nil), prev.Chain...), profile.ID), Scripted: profile.Scripted()})
	res, err := r.Generate(ownRun(ctx), cfg, sid, prompt, nil)
	if MemberRunCanceled(ctx) {
		return "", nil, false, ErrMemberCanceled
	}
	if err != nil {
		return "", nil, false, err
	}
	if res != nil && res.PendingApproval != nil && r.subagentPause != nil && !askedRun(ctx) {
		paused = true
		p := SubagentPause{
			ParentSession: sessionID, ChildSession: sid, Member: profile, HandoffID: handoffID,
			Approval: res.PendingApproval, Release: release,
		}
		r.subagentPause(ctx, p)
		return subagentPausedReport(p), &p, false, nil
	}
	if res != nil && res.PendingApproval != nil {
		// Stopped at a decision nobody can take: close the turn so the conversation can be used again.
		r.EndPausedTurn(sid)
		return subagentReport(res), nil, true, nil
	}
	return subagentReport(res), nil, false, nil
}

// subagentPrompt is what a child run is told: the member's own prompt, what its project says about it (empty
// when it has none), and the task.
func subagentPrompt(profile SubagentDef, projectContext, task string) string {
	if strings.TrimSpace(profile.SystemPrompt) == "" {
		return fmt.Sprintf("[子智能体任务] %s\n请专注完成上述子任务，简洁汇报结果。", task)
	}
	head := strings.TrimSpace(profile.SystemPrompt)
	if projectContext != "" {
		head += "\n\n" + projectContext
	}
	return fmt.Sprintf("%s\n\n[子任务]\n%s\n请专注完成，简洁汇报。", head, task)
}

// subagentSessions holds the session ids a child run is using right now. A session can run only one
// turn at a time, so two hand-offs of one reply that name the same member (or name nobody) cannot
// share an id: the second would fail with "session already has an active handle".
var subagentSessions = struct {
	sync.Mutex
	busy map[string]bool
}{busy: map[string]bool{}}

// leaseSubagentSession returns base when no child is running on it, else base~2, base~3, ... The member
// keeps its own conversation across hand-offs that follow one another; only overlapping ones get a fresh one.
func leaseSubagentSession(base string) (sid string, release func()) {
	subagentSessions.Lock()
	defer subagentSessions.Unlock()
	sid = base
	for n := 2; subagentSessions.busy[sid]; n++ {
		sid = fmt.Sprintf("%s~%d", base, n)
	}
	subagentSessions.busy[sid] = true
	return sid, func() {
		subagentSessions.Lock()
		delete(subagentSessions.busy, sid)
		subagentSessions.Unlock()
	}
}

// subagentReport is what the delegating agent reads. A child that finished its work with tool
// calls can end on an empty message; handing that back verbatim reads as "nothing happened" and
// the parent dispatches the same task again.
func subagentReport(res *RunResult) string {
	if res == nil {
		return "子智能体没有返回内容。"
	}
	if text := strings.TrimSpace(res.Content); text != "" {
		return res.Content
	}
	if res.PendingApproval != nil {
		return fmt.Sprintf("子智能体停在了需要批准的操作上（%s），任务没有完成。", res.PendingApproval.ToolName)
	}
	if res.UsedTools {
		return "子智能体已经执行完毕（调用了工具），但没有给出文字汇报。不要重复派发同一任务；请据已有的工具产出汇总，或换一种问法追问。"
	}
	return "子智能体没有返回内容。"
}

// SetSubagentRegistry attaches the persisted subagent catalog.
func (r *Runner) SetSubagentRegistry(reg *SubagentRegistry) {
	r.subagentReg = reg
}

// SetTeamStore attaches the Work Team record (agent threads and hand-offs).
func (r *Runner) SetTeamStore(s *TeamStore) {
	r.teamStore = s
}

// TeamStore returns the Work Team record when configured.
func (r *Runner) TeamStore() *TeamStore {
	return r.teamStore
}

// SubagentRegistry returns the registry when configured.
func (r *Runner) SubagentRegistry() *SubagentRegistry {
	return r.subagentReg
}
