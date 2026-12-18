package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ResumeKindSubagent marks a pending run that belongs to a team member: the member's own conversation stopped
// for a decision only the person can make (an approval, or a question), while its manager's turn went on.
const ResumeKindSubagent = "subagent"

// SubagentApprovalTTL is how long a member waits for the person before the wait counts as a refusal. A member that
// holds its conversation for good would block every later hand-off to it.
var SubagentApprovalTTL = 30 * time.Minute

// subagentCodeRunes caps the code a pause report carries to the manager; the card the person approves from always
// shows the whole call.
const subagentCodeRunes = 8000

// SubagentPause is a member's run stopped at a decision. The host files it as a pending run (so the person's yes
// resumes the member, not the manager) and shows the card; nothing else resumes it.
type SubagentPause struct {
	ParentSession string // the manager conversation that handed the task over
	ChildSession  string // the member's own conversation, where the checkpoint lives
	Member        SubagentDef
	HandoffID     string // the team-board record of this task; empty when the call was not a hand-off
	Approval      *PendingApproval
	// Release frees the member's conversation for the next hand-off. The host calls it exactly once, when the
	// pause is settled: until then a second task for the same member would land on a paused turn.
	Release func()
}

// ApprovalID is the key the pause is filed and decided under.
func (p SubagentPause) ApprovalID() string {
	if p.Approval == nil {
		return ""
	}
	if p.Approval.ApprovalID != "" {
		return p.Approval.ApprovalID
	}
	return p.Approval.InterruptID
}

// SubagentPauseHook receives a member's pause while the manager's tool call is still running.
type SubagentPauseHook func(ctx context.Context, p SubagentPause)

// SetSubagentPauseHook makes a member's stop at a decision resumable. Without a host hook the member's run just
// ends with a report that says it stopped.
func (r *Runner) SetSubagentPauseHook(h SubagentPauseHook) {
	r.subagentPause = h
}

// MemberLabel is how a member is named to the person.
func MemberLabel(def SubagentDef) string {
	if n := strings.TrimSpace(def.Name); n != "" {
		return n
	}
	if id := strings.TrimSpace(def.ID); id != "" {
		return id
	}
	return "子智能体"
}

// SubagentOutcomeReport is what the manager reads when a member's resumed run ends.
func SubagentOutcomeReport(res *RunResult) string { return subagentReport(res) }

// toolDefFields are the arguments of a tool-making call that the person must see whole before saying yes.
var toolDefFields = []string{"tool_name", "template", "description", "usage_guide", "env_vars", "parameters", "code"}

// IsToolMakingCall reports whether a paused call defines a new tool.
func IsToolMakingCall(toolName string) bool {
	return toolName == "create_tool" || toolName == "create_tool_from_template"
}

// subagentPausedReport is the structured message the manager gets back from a member that stopped for the
// person: a JSON line with everything the card shows (so the manager can say what is being asked), then what to
// do and not to do. The member's task is not finished and must not be handed out again.
func subagentPausedReport(p SubagentPause) string {
	a := p.Approval
	member := MemberLabel(p.Member)
	brief := map[string]any{"approval_id": p.ApprovalID(), "member": member, "tool": a.ToolName}
	var what string
	switch {
	case a.Question != nil:
		brief["kind"] = "subagent_pending_question"
		brief["question"] = clipRunes(a.Question.Prompt, 600)
		what = "在问用户一个问题"
	case IsToolMakingCall(a.ToolName):
		brief["kind"] = "subagent_pending_approval"
		var args map[string]any
		_ = json.Unmarshal([]byte(a.Arguments), &args)
		for _, k := range toolDefFields {
			if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
				if k == "code" {
					v = clipRunes(v, subagentCodeRunes)
				}
				brief[k] = v
			}
		}
		what = "要给自己造一个工具，造之前要用户批准"
	default:
		brief["kind"] = "subagent_pending_approval"
		brief["arguments"] = clipRunes(a.Arguments, 2000)
		what = "要执行一个需要用户批准的操作：" + a.ToolName
	}
	raw, _ := json.Marshal(brief)
	return fmt.Sprintf("[子智能体停在了需要用户决定的地方] 「%s」%s，任务还没有完成。\n%s\n"+
		"这一项已经作为卡片放在用户面前（卡片里写着具体内容）。用户同意后「%s」会自己接着做完，结果会作为系统记录回到这个对话；"+
		"用户拒绝，或 %d 分钟没人处理，也会在这里告诉你。\n"+
		"现在：不要重复派发这个任务，不要自己代做同一件事。用一两句话告诉用户有一项在等他决定（说清是什么、要用到什么），然后结束这一轮。",
		member, what, raw, member, int(SubagentApprovalTTL/time.Minute))
}

// SubagentWaitingNote is the line the team board shows for a hand-off that waits for the person.
func SubagentWaitingNote(p SubagentPause) string {
	a := p.Approval
	switch {
	case a.Question != nil:
		return "等你回答：" + clipRunes(a.Question.Prompt, 80)
	case IsToolMakingCall(a.ToolName):
		var args struct {
			ToolName string `json:"tool_name"`
		}
		_ = json.Unmarshal([]byte(a.Arguments), &args)
		return "等你批准：新建工具 " + args.ToolName
	}
	return "等你批准：" + a.ToolName
}