package bridge

import (
	"context"
	"errors"
	"strings"

	"agentgo/internal/agent"
)

// The team_profile tool reads and changes the team setup of the project a conversation runs in. The page keeps its own
// copy of that setup, so every change announces itself and the page reads it again.

type teamMemberView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
}

type teamProfileView struct {
	ProjectID string           `json:"project_id"`
	StyleID   string           `json:"style_id"`
	Brief     string           `json:"brief"`
	Members   []teamMemberView `json:"members"`
	// Knowledge is every agent's knowledge base in full, keyed by "manager" or a member id: the expert file
	// only has room for part of it.
	Knowledge map[string][]agent.KnowledgeItem `json:"knowledge"`
}

var errNoTeamProject = errors.New("这个对话不属于任何项目，没有可改的团队设定")

// teamProfileOf is the project's stored profile for a conversation, with the project it belongs to.
func (r *Runtime) teamProfileOf(ctx context.Context, sessionID string) (*agent.TeamStore, *agent.TeamProfile, error) {
	store := r.teamStore()
	if store == nil {
		return nil, nil, errTeamStoreUnavailable
	}
	project := store.ProjectOfSession(ctx, sessionID)
	if project == "" {
		return nil, nil, errNoTeamProject
	}
	profile, err := store.Profile(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	if profile == nil {
		return nil, nil, errors.New("这个项目的团队还没有建立：先在 Work Team 页面打开一次")
	}
	return store, profile, nil
}

func (r *Runtime) teamView(ctx context.Context, p *agent.TeamProfile) teamProfileView {
	view := teamProfileView{ProjectID: p.ProjectID, StyleID: p.StyleID, Brief: p.Brief, Members: []teamMemberView{}, Knowledge: p.Knowledge}
	for _, id := range p.MemberIDs {
		m := teamMemberView{ID: id, Note: p.MemberNotes[id]}
		if reg := r.agentRunner.SubagentRegistry(); reg != nil {
			if def, ok, _ := reg.Get(ctx, id); ok {
				m.Name = def.Name
			}
		}
		view.Members = append(view.Members, m)
	}
	return view
}

func (r *Runtime) saveTeamProfile(ctx context.Context, store *agent.TeamStore, p *agent.TeamProfile) (any, error) {
	saved, err := store.SaveProfile(ctx, p.ProjectID, *p)
	if err != nil {
		return nil, err
	}
	emitEvent("team:profile-changed", map[string]any{"project_id": saved.ProjectID})
	return r.teamView(ctx, saved), nil
}

// ReadTeamProfile implements tools.TeamProfileHandler.
func (r *Runtime) ReadTeamProfile(ctx context.Context, sessionID string) (any, error) {
	_, p, err := r.teamProfileOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return r.teamView(ctx, p), nil
}

// SetTeamBrief implements tools.TeamProfileHandler.
func (r *Runtime) SetTeamBrief(ctx context.Context, sessionID, text string) (any, error) {
	store, p, err := r.teamProfileOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	p.Brief = text
	return r.saveTeamProfile(ctx, store, p)
}

// SetTeamMemberNote implements tools.TeamProfileHandler. member is a name or an id of someone on the project's roster.
func (r *Runtime) SetTeamMemberNote(ctx context.Context, sessionID, member, text string) (any, error) {
	store, p, err := r.teamProfileOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	member = strings.TrimSpace(member)
	id := ""
	for _, m := range r.teamView(ctx, p).Members {
		if m.ID == member || strings.EqualFold(strings.TrimSpace(m.Name), member) {
			id = m.ID
			break
		}
	}
	if id == "" {
		return nil, errors.New("团队里没有叫「" + member + "」的成员（先 read 看名册）")
	}
	if p.MemberNotes == nil {
		p.MemberNotes = map[string]string{}
	}
	p.MemberNotes[id] = text
	return r.saveTeamProfile(ctx, store, p)
}
