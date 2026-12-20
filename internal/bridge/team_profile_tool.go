package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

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

// teamProfileWrite makes each change of a profile one step: the model may issue several team_profile calls at once, and
// two that read the same stored profile would otherwise overwrite each other's change.
var teamProfileWrite sync.Mutex

// profileEdit is one change of the project's profile.
type profileEdit struct {
	apply  func(p *agent.TeamProfile) error   // changes the profile that was read
	verify func(got *agent.TeamProfile) error // checks what the store hands back afterwards
	report func(got *agent.TeamProfile) any   // what the tool answers with; nil answers with the whole team view
}

// editTeamProfile reads the profile of the conversation's project, applies the change, stores it and reads it back from
// the store. A change that cannot be seen in the read-back is an error, never a success: what the model reports to the
// person has to rest on what is stored.
func (r *Runtime) editTeamProfile(ctx context.Context, sessionID string, e profileEdit) (any, error) {
	teamProfileWrite.Lock()
	defer teamProfileWrite.Unlock()
	store, p, err := r.teamProfileOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if err := e.apply(p); err != nil {
		return nil, err
	}
	if _, err := store.SaveProfile(ctx, p.ProjectID, *p); err != nil {
		return nil, err
	}
	emitEvent("team:profile-changed", map[string]any{"project_id": p.ProjectID})
	got, err := store.Profile(ctx, p.ProjectID)
	if err != nil || got == nil {
		return nil, fmt.Errorf("写入后读不回来，不能确认已保存（read 看库里现在的内容）：%v", err)
	}
	if err := e.verify(got); err != nil {
		return nil, fmt.Errorf("写入后回读与要写的不一致，按没写成处理（read 看库里现在的内容）：%w", err)
	}
	if e.report != nil {
		return e.report(got), nil
	}
	return r.teamView(ctx, got), nil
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
	return r.editTeamProfile(ctx, sessionID, profileEdit{
		apply: func(p *agent.TeamProfile) error { p.Brief = text; return nil },
		verify: func(got *agent.TeamProfile) error {
			if want := strings.TrimSpace(text); got.Brief != want {
				return fmt.Errorf("项目设定回读为 %d 字，要写的是 %d 字", len([]rune(got.Brief)), len([]rune(want)))
			}
			return nil
		},
	})
}

// SetTeamMemberNote implements tools.TeamProfileHandler. member is a name or an id of someone on the project's roster.
func (r *Runtime) SetTeamMemberNote(ctx context.Context, sessionID, member, text string) (any, error) {
	var id string
	return r.editTeamProfile(ctx, sessionID, profileEdit{
		apply: func(p *agent.TeamProfile) error {
			var err error
			if id, err = r.rosterMemberID(ctx, p, member); err != nil {
				return err
			}
			if p.MemberNotes == nil {
				p.MemberNotes = map[string]string{}
			}
			p.MemberNotes[id] = text
			return nil
		},
		verify: func(got *agent.TeamProfile) error {
			if want := strings.TrimSpace(text); got.MemberNotes[id] != want {
				return fmt.Errorf("成员备注回读为 %d 字，要写的是 %d 字", len([]rune(got.MemberNotes[id])), len([]rune(want)))
			}
			return nil
		},
	})
}

// rosterMemberID resolves a name or an id to someone on the project's roster.
func (r *Runtime) rosterMemberID(ctx context.Context, p *agent.TeamProfile, member string) (string, error) {
	member = strings.TrimSpace(member)
	for _, m := range r.teamView(ctx, p).Members {
		if m.ID == member || strings.EqualFold(strings.TrimSpace(m.Name), member) {
			return m.ID, nil
		}
	}
	return "", errors.New("团队里没有叫「" + member + "」的成员（先 read 看名册）")
}

// knowledgeOwner is the key a knowledge base is stored under: "manager" for the management agent, else a roster member's id.
func (r *Runtime) knowledgeOwner(ctx context.Context, p *agent.TeamProfile, target string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(target), "manager") {
		return "manager", nil
	}
	return r.rosterMemberID(ctx, p, target)
}

// knowledgeReceipt is what a knowledge write answers with: what the store holds after the change, read back from it.
// It is short on purpose, so what the model tells the person can quote it.
type knowledgeReceipt struct {
	Action     string   `json:"action"`
	Agent      string   `json:"agent"`
	Title      string   `json:"title"`
	Replaced   bool     `json:"replaced,omitempty"`
	StoredRune int      `json:"stored_runes,omitempty"`
	Titles     []string `json:"titles_now"`
	Verified   string   `json:"verified"`
}

func knowledgeTitles(items []agent.KnowledgeItem) []string {
	titles := make([]string, 0, len(items))
	for _, it := range items {
		titles = append(titles, it.Title)
	}
	return titles
}

func findKnowledge(items []agent.KnowledgeItem, title string) (agent.KnowledgeItem, bool) {
	for _, it := range items {
		if it.Title == title {
			return it, true
		}
	}
	return agent.KnowledgeItem{}, false
}

// SetTeamKnowledge implements tools.TeamProfileHandler. The title names the entry: writing a title that exists replaces
// that entry (its id stays), any other title adds one.
func (r *Runtime) SetTeamKnowledge(ctx context.Context, sessionID, target, title, body string) (any, error) {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	var owner string
	replaced := false
	return r.editTeamProfile(ctx, sessionID, profileEdit{
		apply: func(p *agent.TeamProfile) error {
			var err error
			if owner, err = r.knowledgeOwner(ctx, p, target); err != nil {
				return err
			}
			if p.Knowledge == nil {
				p.Knowledge = map[string][]agent.KnowledgeItem{}
			}
			items := append([]agent.KnowledgeItem(nil), p.Knowledge[owner]...)
			for i := range items {
				if items[i].Title == title {
					items[i].Body, items[i].UpdatedAt = body, time.Now().Unix()
					replaced = true
					break
				}
			}
			if !replaced {
				items = append(items, agent.KnowledgeItem{Title: title, Body: body})
			}
			p.Knowledge[owner] = items
			return nil
		},
		verify: func(got *agent.TeamProfile) error {
			it, ok := findKnowledge(got.Knowledge[owner], title)
			if !ok {
				return fmt.Errorf("库里没有标题为「%s」的条目", title)
			}
			if it.Body != body {
				return fmt.Errorf("条目「%s」回读为 %d 字，要写的是 %d 字", title, len([]rune(it.Body)), len([]rune(body)))
			}
			return nil
		},
		report: func(got *agent.TeamProfile) any {
			return knowledgeReceipt{Action: "set_knowledge", Agent: owner, Title: title, Replaced: replaced, StoredRune: len([]rune(body)),
				Titles: knowledgeTitles(got.Knowledge[owner]), Verified: "已从库里读回，条目在、正文一致"}
		},
	})
}

// RemoveTeamKnowledge implements tools.TeamProfileHandler.
func (r *Runtime) RemoveTeamKnowledge(ctx context.Context, sessionID, target, title string) (any, error) {
	title = strings.TrimSpace(title)
	var owner string
	return r.editTeamProfile(ctx, sessionID, profileEdit{
		apply: func(p *agent.TeamProfile) error {
			var err error
			if owner, err = r.knowledgeOwner(ctx, p, target); err != nil {
				return err
			}
			var kept []agent.KnowledgeItem
			for _, it := range p.Knowledge[owner] {
				if it.Title != title {
					kept = append(kept, it)
				}
			}
			if len(kept) == len(p.Knowledge[owner]) {
				titles := knowledgeTitles(p.Knowledge[owner])
				for i := range titles {
					titles[i] = "「" + titles[i] + "」"
				}
				return errors.New("「" + target + "」的知识库里没有标题为「" + title + "」的条目；现有：" + strings.Join(titles, "、"))
			}
			p.Knowledge[owner] = kept
			return nil
		},
		verify: func(got *agent.TeamProfile) error {
			if _, still := findKnowledge(got.Knowledge[owner], title); still {
				return fmt.Errorf("库里仍有标题为「%s」的条目", title)
			}
			return nil
		},
		report: func(got *agent.TeamProfile) any {
			return knowledgeReceipt{Action: "remove_knowledge", Agent: owner, Title: title, Titles: knowledgeTitles(got.Knowledge[owner]),
				Verified: "已从库里读回，条目已不在"}
		},
	})
}
