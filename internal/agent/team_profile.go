package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	profileMaxMembers   = 60
	profileBriefRunes   = 4000
	profileNoteRunes    = 1500
	profileStyleIDRunes = 80

	knowledgeManagerKey = "manager"
	knowledgeMaxItems   = 20
	knowledgeTitleRunes = 40
	knowledgeBodyRunes  = 6000
	knowledgeIDRunes    = 40
	// knowledgeContextRunes caps what one member is handed from its knowledge base per task.
	knowledgeContextRunes = 6000
)

// KnowledgeItem is one entry of an agent's knowledge base: reference material the project owner wrote for it.
type KnowledgeItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	UpdatedAt int64  `json:"updated_at"`
}

// TeamProfile is how one project sets its Work Team up: who is on the roster, the management
// style, what the project is about (Brief) and what each member must know about it (MemberNotes,
// keyed by sub-agent id). The sub-agents themselves are global; only this selection is per project.
type TeamProfile struct {
	ProjectID   string            `json:"project_id"`
	StyleID     string            `json:"style_id"`
	MemberIDs   []string          `json:"member_ids"`
	Seeded      bool              `json:"seeded"`
	Brief       string            `json:"brief"`
	MemberNotes map[string]string `json:"member_notes"`
	// Knowledge is each agent's knowledge base, keyed by "manager" (the management agent) or a sub-agent id.
	Knowledge map[string][]KnowledgeItem `json:"knowledge"`
	UpdatedAt int64                      `json:"updated_at"`
}

// normalizeKnowledge keeps the entries that can be read: the management agent's and those of someone on the roster.
func normalizeKnowledge(in map[string][]KnowledgeItem, onRoster map[string]bool) (map[string][]KnowledgeItem, error) {
	out := map[string][]KnowledgeItem{}
	now := time.Now().Unix()
	for key, items := range in {
		key = strings.TrimSpace(key)
		if key != knowledgeManagerKey && !onRoster[key] {
			continue
		}
		if len(items) > knowledgeMaxItems {
			return nil, fmt.Errorf("每位智能体的知识库最多 %d 条", knowledgeMaxItems)
		}
		seen := map[string]bool{}
		kept := make([]KnowledgeItem, 0, len(items))
		for i, it := range items {
			it.Title, it.Body = strings.TrimSpace(it.Title), strings.TrimSpace(it.Body)
			if it.Title == "" || it.Body == "" {
				continue
			}
			if utf8.RuneCountInString(it.Title) > knowledgeTitleRunes {
				return nil, fmt.Errorf("知识条目标题最多 %d 字", knowledgeTitleRunes)
			}
			if utf8.RuneCountInString(it.Body) > knowledgeBodyRunes {
				return nil, fmt.Errorf("知识条目正文最多 %d 字", knowledgeBodyRunes)
			}
			it.ID = strings.TrimSpace(it.ID)
			if it.ID == "" || seen[it.ID] || utf8.RuneCountInString(it.ID) > knowledgeIDRunes {
				it.ID = fmt.Sprintf("k%d-%d", now, i)
			}
			seen[it.ID] = true
			if it.UpdatedAt == 0 {
				it.UpdatedAt = now
			}
			kept = append(kept, it)
		}
		if len(kept) > 0 {
			out[key] = kept
		}
	}
	return out, nil
}

// Normalize trims the profile to what can be stored and returns an error for what cannot.
func (p *TeamProfile) Normalize() error {
	p.StyleID = strings.TrimSpace(p.StyleID)
	if utf8.RuneCountInString(p.StyleID) > profileStyleIDRunes {
		return errors.New("风格标识过长")
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(p.MemberIDs))
	for _, id := range p.MemberIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) > profileMaxMembers {
		return fmt.Errorf("名册最多 %d 人", profileMaxMembers)
	}
	p.MemberIDs = ids
	p.Brief = strings.TrimSpace(p.Brief)
	if utf8.RuneCountInString(p.Brief) > profileBriefRunes {
		return fmt.Errorf("项目设定最多 %d 字", profileBriefRunes)
	}
	notes := map[string]string{}
	for id, note := range p.MemberNotes {
		id, note = strings.TrimSpace(id), strings.TrimSpace(note)
		if id == "" || note == "" {
			continue
		}
		if !seen[id] {
			continue // a note for someone not on the roster has nobody to read it
		}
		if utf8.RuneCountInString(note) > profileNoteRunes {
			return fmt.Errorf("成员备注最多 %d 字", profileNoteRunes)
		}
		notes[id] = note
	}
	p.MemberNotes = notes
	knowledge, err := normalizeKnowledge(p.Knowledge, seen)
	if err != nil {
		return err
	}
	p.Knowledge = knowledge
	return nil
}

// Profile returns the project's team profile, or nil when it has never been saved.
func (s *TeamStore) Profile(ctx context.Context, project string) (*TeamProfile, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM team_profiles WHERE project_id=?`, project).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p TeamProfile
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		return nil, fmt.Errorf("team profile of %q is damaged: %w", project, err)
	}
	p.ProjectID = project
	if p.MemberIDs == nil {
		p.MemberIDs = []string{}
	}
	if p.MemberNotes == nil {
		p.MemberNotes = map[string]string{}
	}
	if p.Knowledge == nil {
		p.Knowledge = map[string][]KnowledgeItem{}
	}
	return &p, nil
}

// SaveProfile stores the project's team profile, replacing the earlier one.
func (s *TeamStore) SaveProfile(ctx context.Context, project string, p TeamProfile) (*TeamProfile, error) {
	if err := p.Normalize(); err != nil {
		return nil, err
	}
	p.ProjectID = project
	p.UpdatedAt = time.Now().Unix()
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO team_profiles(project_id, data, updated_at) VALUES(?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`,
		project, string(raw), p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// AnyProfile reports whether any project has saved a team profile. A project with none of its own
// only inherits the roster a person built before projects existed while nobody has saved one.
func (s *TeamStore) AnyProfile(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_profiles`).Scan(&n)
	return n > 0, err
}

// ProjectOfSession is the project a conversation is bound to ("" when it has none).
func (s *TeamStore) ProjectOfSession(ctx context.Context, sessionID string) string {
	var project string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT project_id FROM chat_session_projects WHERE session_id = ?), '')`, sessionID).Scan(&project)
	return project
}

// MemberContext is what a member is told about the project its management agent is working in: the project
// brief and the member's own note. It is empty when the project has no profile or the member is not on its roster.
func (s *TeamStore) MemberContext(ctx context.Context, sessionID, memberID string) string {
	profile, err := s.Profile(ctx, s.ProjectOfSession(ctx, sessionID))
	if err != nil || profile == nil || memberID == "" {
		return ""
	}
	onRoster := false
	for _, id := range profile.MemberIDs {
		onRoster = onRoster || id == memberID
	}
	if !onRoster {
		return ""
	}
	var parts []string
	if profile.Brief != "" {
		parts = append(parts, "[这个项目]\n"+profile.Brief)
	}
	if note := profile.MemberNotes[memberID]; note != "" {
		parts = append(parts, "[你在这个项目里要注意的]\n"+note)
	}
	if kb := knowledgeContext(profile.Knowledge[memberID]); kb != "" {
		parts = append(parts, "[你的知识库（项目负责人给你的参考资料，按需取用）]\n"+kb)
	}
	return strings.Join(parts, "\n\n")
}

// knowledgeContext lays an agent's knowledge entries out as text, stopping at the entry that would pass the size cap.
func knowledgeContext(items []KnowledgeItem) string {
	var b strings.Builder
	left := knowledgeContextRunes
	for _, it := range items {
		entry := "## " + it.Title + "\n" + it.Body + "\n"
		n := utf8.RuneCountInString(entry)
		if n > left {
			fmt.Fprintf(&b, "（还有「%s」等条目因篇幅没有附上）\n", it.Title)
			break
		}
		left -= n
		b.WriteString(entry)
	}
	return strings.TrimSpace(b.String())
}

// memberProjectContext is MemberContext when a team record is attached.
func (r *Runner) memberProjectContext(ctx context.Context, sessionID, memberID string) string {
	if r == nil || r.teamStore == nil {
		return ""
	}
	return r.teamStore.MemberContext(ctx, sessionID, memberID)
}
