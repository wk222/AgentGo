package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

const (
	sendMemberMessageTool = "send_member_message"
	checkInboxTool        = "check_inbox"
	askMemberTool         = "ask_member"
)

// memberMailToolNames are the tools a team member's run is offered directly.
var memberMailToolNames = []string{sendMemberMessageTool, checkInboxTool, askMemberTool}

type sendMemberMessageInput struct {
	To   string `json:"to" jsonschema:"description=Name of the team member to leave the message for"`
	Text string `json:"text" jsonschema:"description=What to tell them; they read it when their next task starts or when they check their inbox, so write it so it makes sense without this conversation"`
}

type askMemberInput struct {
	To       string `json:"to" jsonschema:"description=Name of the team member to ask"`
	Question string `json:"question" jsonschema:"description=The question, with the background they need; they cannot see this conversation"`
}

type memberMailOutput struct {
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

type checkInboxInput struct{}

// RegisterMemberMailTools adds send_member_message, check_inbox and ask_member, which only a team member's run can
// use (the manager hands out work with invoke_subagent or run_task_graph).
func RegisterMemberMailTools(r *tools.Registry, runner *Runner, llm func() LLMSettings) error {
	if runner == nil || r == nil || !MemberMailEnabled() {
		return nil
	}
	only := func(ctx context.Context) (memberIdentity, string) {
		me, ok := memberFrom(ctx)
		switch {
		case !ok:
			return me, "只有团队成员能在做任务时用它；经理请用 invoke_subagent 或 run_task_graph 派活。"
		case runner.teamStore == nil || runner.subagentReg == nil:
			return me, "团队没有可用的成员名册"
		}
		return me, ""
	}

	send, err := utils.InferTool(sendMemberMessageTool,
		"Leave a message for another team member. They read it when their next task starts, or when they call check_inbox; "+
			"you get no answer. Use it for what they will need later; use ask_member when you need the answer now.",
		func(ctx context.Context, in sendMemberMessageInput) (memberMailOutput, error) {
			me, problem := only(ctx)
			if problem != "" {
				return memberMailOutput{Error: problem}, nil
			}
			to, err := runner.colleague(ctx, me, in.To)
			if err != nil {
				return memberMailOutput{Error: err.Error()}, nil
			}
			_, err = runner.teamStore.PostMessage(ctx, TeamMessage{
				ProjectID: runner.teamStore.ProjectOfSession(ctx, me.Parent), FromID: me.ID, FromName: me.Name,
				ToID: to.ID, ToName: to.Name, Kind: MailMessage, Body: in.Text,
			}, loadMailLimits().maxUnread)
			switch {
			case errors.Is(err, ErrInboxFull):
				return memberMailOutput{Error: "「" + to.Name + "」的收件箱满了（有留言他还没读）；这条没有发出去，别再发。"}, nil
			case err != nil:
				return memberMailOutput{Error: err.Error()}, nil
			}
			return memberMailOutput{Result: "已留言给「" + to.Name + "」。他会在下次开工时（或查收件箱时）看到，不会回复你。"}, nil
		})
	if err != nil {
		return err
	}
	check, err := utils.InferTool(checkInboxTool,
		"Read the messages other team members left for you since you last looked (each is shown once).",
		func(ctx context.Context, _ checkInboxInput) (memberMailOutput, error) {
			me, problem := only(ctx)
			if problem != "" {
				return memberMailOutput{Error: problem}, nil
			}
			msgs, err := runner.teamStore.TakeInbox(ctx, runner.teamStore.ProjectOfSession(ctx, me.Parent), me.ID, loadMailLimits().retention)
			if err != nil {
				return memberMailOutput{Error: err.Error()}, nil
			}
			if len(msgs) == 0 {
				return memberMailOutput{Result: "没有新留言。"}, nil
			}
			return memberMailOutput{Result: formatInbox(msgs)}, nil
		})
	if err != nil {
		return err
	}
	ask, err := utils.InferTool(askMemberTool,
		"Ask another team member a question and wait for the answer (up to two minutes). They answer from what you write "+
			"and what their project says, not from the task they may be doing now, so put the background in the question.",
		func(ctx context.Context, in askMemberInput) (memberMailOutput, error) {
			me, problem := only(ctx)
			if problem != "" {
				return memberMailOutput{Error: problem}, nil
			}
			if strings.TrimSpace(in.Question) == "" {
				return memberMailOutput{Error: "question 不能为空"}, nil
			}
			to, err := runner.colleague(ctx, me, in.To)
			if err != nil {
				return memberMailOutput{Error: err.Error()}, nil
			}
			answer, err := runner.askMember(ctx, llm(), me, to, in.Question)
			if err != nil {
				if errors.Is(err, ErrMemberCanceled) {
					return memberMailOutput{Error: err.Error()}, err
				}
				return memberMailOutput{Error: err.Error()}, nil
			}
			return memberMailOutput{Result: "「" + to.Name + "」的回答：\n" + answer}, nil
		})
	if err != nil {
		return err
	}
	// Deferred: only a member working in a team has a use for them (the first-turn list has a byte budget); the
	// member is told about them in the context it starts with and fetches them with tool_search.
	r.Declare(tools.Spec{Name: sendMemberMessageTool, Source: "builtin", Deferred: true, Mutating: true, Risk: governance.RiskLow})
	r.Declare(tools.Spec{Name: checkInboxTool, Source: "builtin", Deferred: true, Risk: governance.RiskLow})
	r.Declare(tools.Spec{Name: askMemberTool, Source: "builtin", Deferred: true, Risk: governance.RiskHigh})
	r.AddTool(send)
	r.AddTool(check)
	r.AddTool(ask)
	return nil
}
