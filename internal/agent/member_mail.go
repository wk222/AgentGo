package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agentgo/internal/governance"
)

// Members talk to each other through three tools: a message left in the other's inbox (send_member_message), the
// own inbox (check_inbox), and a question answered on the spot (ask_member).
//
// A member that is working cannot be interrupted (it is inside one model run), so a message reaches it at its next
// start or when it calls check_inbox, never in the middle of a thought. ask_member is a bounded run of the other
// member on a conversation of its own; the other member answers from what it is told in the question and what its
// project says, not from the task it may be working on right now.

// MemberMailEnabled is false when AGENTGO_MEMBER_MAIL=0.
func MemberMailEnabled() bool { return strings.TrimSpace(os.Getenv("AGENTGO_MEMBER_MAIL")) != "0" }

type mailLimits struct {
	maxUnread  int
	retention  time.Duration
	askTimeout time.Duration
	askDepth   int // how many members deep a question may be passed on
}

// loadMailLimits reads the limits from the environment. None of the numbers is measured; they are settings.
func loadMailLimits() mailLimits {
	return mailLimits{
		maxUnread:  envPositive("AGENTGO_MEMBER_INBOX_MAX", 20),
		retention:  time.Duration(envPositive("AGENTGO_MEMBER_MAIL_HOURS", 24)) * time.Hour,
		askTimeout: time.Duration(envPositive("AGENTGO_ASK_TIMEOUT_SEC", 120)) * time.Second,
		askDepth:   envPositive("AGENTGO_ASK_MAX_DEPTH", 2),
	}
}

// memberIdentity says who a run is: the member's id and name, the manager's conversation it works for, and the
// members whose questions led to this run (itself last), which is what keeps a question from going round in a circle.
type memberIdentity struct {
	Parent string
	ID     string
	Name   string
	Chain  []string
	// Scripted marks an app or tool member: its run makes one fixed call and answers with what comes back,
	// so recalling memories for it (and remembering its answer) has nothing to work with.
	Scripted bool
}

type memberIdentityKey struct{}
type askRunKey struct{}

func withMember(ctx context.Context, id memberIdentity) context.Context {
	return context.WithValue(ctx, memberIdentityKey{}, id)
}

func memberFrom(ctx context.Context) (memberIdentity, bool) {
	id, ok := ctx.Value(memberIdentityKey{}).(memberIdentity)
	return id, ok && id.ID != ""
}

// ResumedMemberContext gives a member's run that continues after an approval the identity it had when it started,
// so its mail tools still know who is asking. The chain of questions that led here is not kept across a pause.
func (r *Runner) ResumedMemberContext(ctx context.Context, parent, member string) context.Context {
	if r == nil || r.subagentReg == nil || member == "" {
		return ctx
	}
	def, ok, err := r.subagentReg.Get(ctx, member)
	if err != nil || !ok {
		return ctx
	}
	return withMember(ctx, memberIdentity{Parent: parent, ID: def.ID, Name: def.Name, Chain: []string{def.ID}, Scripted: def.Scripted()})
}

// asAskedRun marks a run that answers a question: if it stops at an approval there is nobody to file it with.
func asAskedRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, askRunKey{}, true)
}

func askedRun(ctx context.Context) bool { v, _ := ctx.Value(askRunKey{}).(bool); return v }

// colleagues are the members id can talk to: the rest of the project's team, or every enabled member when the
// project has no team set up.
func (r *Runner) colleagues(ctx context.Context, parent, selfID string) []SubagentDef {
	if r == nil || r.subagentReg == nil {
		return nil
	}
	var pool []SubagentDef
	if r.teamStore != nil {
		if p, err := r.teamStore.Profile(ctx, r.teamStore.ProjectOfSession(ctx, parent)); err == nil && p != nil && len(p.MemberIDs) > 0 {
			for _, id := range p.MemberIDs {
				if d, ok, err := r.subagentReg.Get(ctx, id); err == nil && ok {
					pool = append(pool, d)
				}
			}
		}
	}
	if pool == nil {
		pool, _ = r.subagentReg.ListEnabled(ctx, 20)
	}
	out := make([]SubagentDef, 0, len(pool))
	for _, d := range pool {
		if d.Enabled && d.ID != selfID {
			out = append(out, d)
		}
	}
	return out
}

// colleague finds one by name or id among the members id can talk to.
func (r *Runner) colleague(ctx context.Context, me memberIdentity, key string) (SubagentDef, error) {
	key = strings.TrimSpace(key)
	all := r.colleagues(ctx, me.Parent, me.ID)
	for _, d := range all {
		if d.ID == key || d.Name == key {
			return d, nil
		}
	}
	if key == me.ID || key == me.Name {
		return SubagentDef{}, errors.New("不能给自己发（留言、提问都要找别的成员）")
	}
	names := make([]string, len(all))
	for i, d := range all {
		names[i] = d.Name
	}
	return SubagentDef{}, fmt.Errorf("团队里没有叫「%s」的成员；可以找：%s", key, strings.Join(names, "、"))
}

// memberMailContext is what a member is told at the start of a task about the others: what they left for it, and
// who is on the team. Reading the messages marks them read.
func (r *Runner) memberMailContext(ctx context.Context, parent string, profile SubagentDef) string {
	if !MemberMailEnabled() || r == nil || r.teamStore == nil || profile.ID == "" {
		return ""
	}
	var parts []string
	project := r.teamStore.ProjectOfSession(ctx, parent)
	if msgs, err := r.teamStore.TakeInbox(ctx, project, profile.ID, loadMailLimits().retention); err == nil && len(msgs) > 0 {
		parts = append(parts, "[同事给你的留言]（开工前留下的，读完按需处理）\n"+formatInbox(msgs))
	}
	if mates := r.colleagues(ctx, parent, profile.ID); len(mates) > 0 {
		names := make([]string, len(mates))
		for i, d := range mates {
			names[i] = d.Name
		}
		parts = append(parts, "[团队里的同事] "+strings.Join(names, "、")+"。需要他们手里的信息时，直接调用 ask_member（当场问，等回答）或 send_member_message（留言，对方下次开工时看到）；没调用工具就不要说自己问过、留过言；用不着就别问。")
	}
	return strings.Join(parts, "\n\n")
}

// joinContext puts the non-empty parts of a member's context one after another.
func joinContext(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

// askMember puts a question to a colleague and waits for the answer. The colleague runs on a conversation of its
// own for at most the ask timeout; what it says is returned, and the question and answer are kept on the record.
func (r *Runner) askMember(ctx context.Context, cfg LLMSettings, me memberIdentity, target SubagentDef, question string) (string, error) {
	lim := loadMailLimits()
	for _, id := range me.Chain {
		if id == target.ID {
			return "", fmt.Errorf("「%s」已经在这条提问链上了（有人在等他的回答），不能再问他；换个人问，或自己做判断", target.Name)
		}
	}
	if len(me.Chain) > lim.askDepth {
		return "", fmt.Errorf("提问已经转了 %d 层，不能再往下问；自己做判断，或把缺的信息写进汇报", lim.askDepth)
	}
	if r.teamStore == nil {
		return "", errors.New("团队没有可用的成员名册")
	}
	project := r.teamStore.ProjectOfSession(ctx, me.Parent)
	line := TeamMessage{ProjectID: project, FromID: me.ID, FromName: me.Name, ToID: target.ID, ToName: target.Name}
	q := line
	q.Kind, q.Body = MailQuestion, question
	if _, err := r.teamStore.PostMessage(ctx, q, 0); err != nil {
		return "", err
	}

	actx, cancel := context.WithTimeout(asAskedRun(ctx), lim.askTimeout)
	defer cancel()
	actx = governance.WithSubagentDepth(actx, governance.SubagentDepth(ctx)+1)
	prompt := fmt.Sprintf("同事「%s」向你提问。请直接用文字回答；不要派活、不要改文件，不确定就说不确定。\n%s", me.Name, strings.TrimSpace(question))
	out, _, unfinished, err := r.runSubagentFull(actx, cfg, me.Parent, target, prompt, "")
	switch {
	case MemberRunCanceled(ctx):
		return "", ErrMemberCanceled
	case errors.Is(actx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("「%s」在 %d 秒内没有回答；自己做判断，或留言给他", target.Name, int(lim.askTimeout/time.Second))
	case err != nil:
		return "", fmt.Errorf("「%s」没能回答：%v", target.Name, err)
	case unfinished:
		return "", fmt.Errorf("「%s」要先经用户批准某项操作才能回答，这次提问没有完成；自己做判断，或留言给他", target.Name)
	}
	a := line
	a.FromID, a.FromName, a.ToID, a.ToName = target.ID, target.Name, me.ID, me.Name
	a.Kind, a.Body = MailAnswer, out
	_, _ = r.teamStore.PostMessage(context.WithoutCancel(ctx), a, 0)
	return out, nil
}
