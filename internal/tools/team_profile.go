package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
)

// TeamProfileHandler is implemented by the host that keeps the Work Team's per-project setup.
type TeamProfileHandler interface {
	// ReadTeamProfile describes the team setup of the project the conversation runs in.
	ReadTeamProfile(ctx context.Context, sessionID string) (any, error)
	// SetTeamBrief replaces the project brief that every agent of the team is told.
	SetTeamBrief(ctx context.Context, sessionID, text string) (any, error)
	// SetTeamMemberNote sets (or, with empty text, clears) what one member must know about this project.
	SetTeamMemberNote(ctx context.Context, sessionID, member, text string) (any, error)
	// SetTeamKnowledge writes one knowledge entry of an agent ("manager" or a member): a title that already exists is replaced, a new one is added.
	SetTeamKnowledge(ctx context.Context, sessionID, agent, title, body string) (any, error)
	// RemoveTeamKnowledge deletes the knowledge entry with this title from an agent.
	RemoveTeamKnowledge(ctx context.Context, sessionID, agent, title string) (any, error)
	// AddTeamAppMember puts one action of a registered app on the roster as a member that makes the call without a model.
	AddTeamAppMember(ctx context.Context, sessionID, name, role, app, action, args string) (any, error)
	// AddTeamToolMember puts one registered tool on the roster as a member that makes the call without a model.
	AddTeamToolMember(ctx context.Context, sessionID, name, role, tool, args string) (any, error)
}

var (
	teamProfileMu      sync.RWMutex
	teamProfileHandler TeamProfileHandler
)

// SetTeamProfileHandler wires the team store into the team_profile tool.
func SetTeamProfileHandler(h TeamProfileHandler) {
	teamProfileMu.Lock()
	teamProfileHandler = h
	teamProfileMu.Unlock()
}

type teamProfileInput struct {
	Action    string `json:"action" jsonschema:"description=read | set_brief | set_note | set_knowledge | remove_knowledge | add_app_member | add_tool_member"`
	Text      string `json:"text,omitempty" jsonschema:"description=New brief (replaces all), note (empty clears) or knowledge entry body"`
	Member    string `json:"member,omitempty" jsonschema:"description=Member name or id (set_note, set_knowledge, remove_knowledge); 'manager' for the management agent's own knowledge"`
	Title     string `json:"title,omitempty" jsonschema:"description=Knowledge entry title (set_knowledge, remove_knowledge); an existing title is replaced"`
	Role      string `json:"role,omitempty" jsonschema:"description=add_app_member: what the member does, one short line"`
	App       string `json:"app,omitempty" jsonschema:"description=add_app_member: the registered app's name"`
	AppAction string `json:"app_action,omitempty" jsonschema:"description=add_app_member: the app action this member calls (member is the name it gets on the roster)"`
	Tool      string `json:"tool,omitempty" jsonschema:"description=add_tool_member: the registered tool's name (member is the name it gets on the roster)"`
	Args      string `json:"args,omitempty" jsonschema:"description=add_app_member / add_tool_member: default request fields (tool arguments) as a JSON object; the task's own fields override them"`
}

type teamProfileOutput struct {
	Success bool   `json:"success"`
	Action  string `json:"action"`
	Result  any    `json:"result,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RegisterTeamProfileTool registers `team_profile`: the management agent reads and changes how the
// Work Team is set up for the project of this conversation, so the person can do it by talking.
func RegisterTeamProfileTool(r *Registry) error {
	t, err := utils.InferTool("team_profile",
		"Read or change the Work Team setup of this conversation's project: the project brief every team agent is told, a member's note for this project, and each agent's knowledge base (reference entries with a title and a body). "+
			"Use when the user wants those changed. read first: set_brief replaces the whole brief; set_knowledge replaces the entry with the same title, so carry over the text you were not asked to change. "+
			"set_knowledge and remove_knowledge answer with a receipt read back from the store (titles_now lists what the agent's knowledge base holds). A write counts as done only when you called the tool and it returned success; tell the user only what a receipt shows, and say plainly which writes you did not make or that failed.",
		func(ctx context.Context, in teamProfileInput) (teamProfileOutput, error) {
			teamProfileMu.RLock()
			h := teamProfileHandler
			teamProfileMu.RUnlock()
			action := strings.ToLower(strings.TrimSpace(in.Action))
			if h == nil {
				return teamProfileOutput{Action: action, Error: "the team setup is not available in this host"}, nil
			}
			sid := governance.SessionIDFromContext(ctx)
			done := func(res any, err error, msg string) (teamProfileOutput, error) {
				if err != nil {
					return teamProfileOutput{Action: action, Error: err.Error()}, nil
				}
				return teamProfileOutput{Success: true, Action: action, Result: res, Message: msg}, nil
			}
			switch action {
			case "read":
				res, err := h.ReadTeamProfile(ctx, sid)
				return done(res, err, "")
			case "set_brief":
				res, err := h.SetTeamBrief(ctx, sid, in.Text)
				return done(res, err, "已保存项目设定，下一个任务起生效。")
			case "set_note":
				if strings.TrimSpace(in.Member) == "" {
					return done(nil, fmt.Errorf("member is required"), "")
				}
				res, err := h.SetTeamMemberNote(ctx, sid, in.Member, in.Text)
				return done(res, err, "已保存成员备注，下一次派活起生效。")
			case "set_knowledge":
				if strings.TrimSpace(in.Member) == "" || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Text) == "" {
					return done(nil, fmt.Errorf("member, title and text are required"), "")
				}
				res, err := h.SetTeamKnowledge(ctx, sid, in.Member, in.Title, in.Text)
				return done(res, err, "已保存知识条目，下一次派活起生效。")
			case "remove_knowledge":
				if strings.TrimSpace(in.Member) == "" || strings.TrimSpace(in.Title) == "" {
					return done(nil, fmt.Errorf("member and title are required"), "")
				}
				res, err := h.RemoveTeamKnowledge(ctx, sid, in.Member, in.Title)
				return done(res, err, "已删除知识条目。")
			case "add_app_member":
				if strings.TrimSpace(in.Member) == "" || strings.TrimSpace(in.App) == "" || strings.TrimSpace(in.AppAction) == "" {
					return done(nil, fmt.Errorf("member (the name on the roster), app and app_action are required"), "")
				}
				res, err := h.AddTeamAppMember(ctx, sid, in.Member, in.Role, in.App, in.AppAction, in.Args)
				return done(res, err, "已把应用动作加为团队成员，下一次派活起可以派给它；task 只写 JSON 请求。")
			case "add_tool_member":
				if strings.TrimSpace(in.Member) == "" || strings.TrimSpace(in.Tool) == "" {
					return done(nil, fmt.Errorf("member (the name on the roster) and tool are required"), "")
				}
				res, err := h.AddTeamToolMember(ctx, sid, in.Member, in.Role, in.Tool, in.Args)
				return done(res, err, "已把工具加为团队成员，下一次派活起可以派给它；task 只写这个工具的 JSON 参数。")
			default:
				return done(nil, fmt.Errorf("unknown action %q, use read/set_brief/set_note/set_knowledge/remove_knowledge/add_app_member/add_tool_member", in.Action), "")
			}
		},
	)
	if err != nil {
		return err
	}
	// Deferred: only the management agent of a Work Team has a use for it, so the other conversations do not pay for its schema
	// on every turn (the first-turn list has a byte budget). The management agent's rules tell it to fetch it with tool_search.
	r.Declare(Spec{Name: "team_profile", Source: "builtin", Deferred: true, Risk: governance.RiskMedium})
	r.AddTool(t)
	return nil
}
