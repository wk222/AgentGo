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
	Action string `json:"action" jsonschema:"description=read | set_brief | set_note"`
	Text   string `json:"text,omitempty" jsonschema:"description=New brief (replaces all) or note (empty clears)"`
	Member string `json:"member,omitempty" jsonschema:"description=Member name or id (set_note)"`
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
		"Read or change the Work Team setup of this conversation's project: the project brief every team agent is told, and a member's note for this project. "+
			"Use when the user wants those changed. read first: set_brief replaces the whole brief.",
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
			default:
				return done(nil, fmt.Errorf("unknown action %q, use read/set_brief/set_note", in.Action), "")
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
