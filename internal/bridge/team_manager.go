package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentgo/internal/agent"
)

// The management agent's expert file (team-manager.md) is normally written by the Work Team page
// (teamModel.ts managerMarkdown). The backend writes the same file so a changed roster, brief, note or knowledge
// entry reaches the manager without the page being open. The words come from team_manager_text.go (generated from
// the page's model); testdata/manager_expert_golden.json holds the layout to the page's output.

type teamStyle struct{ ID, Name, Rules string }

type rosterEntry struct{ Name, Role string }

type rosterNote struct{ Name, Note string }

// jsWhite is JavaScript's \s as a regexp class body.
const jsWhite = `\s\x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var noteBreak = regexp.MustCompile(`[` + jsWhite + `]*\n[` + jsWhite + `]*`)

func rosterLine(m rosterEntry) string {
	role := oneLine(m.Role, teamMaxRoleRunes)
	if role == "" {
		role = "通用成员"
	}
	return "- " + oneLine(m.Name, teamMaxNameRunes) + "：" + role
}

// managerExpertMarkdown is the expert file the management agent runs from. What does not fit the engine's limit
// is cut in order of how little the team loses: the notes, the project text, the roster's tail.
func managerExpertMarkdown(style teamStyle, members []rosterEntry, brief string, notes []rosterNote, knowledge []agent.KnowledgeItem) string {
	head := strings.Join([]string{
		"---",
		"name: 团队助理",
		"summary: " + jsQuote(oneLine("团队管理智能体 · "+style.Name+"：拆任务、派给成员、汇总并核对", 100)),
		"category: team",
		"order: 0",
		"---",
	}, "\n")
	var lines []string
	for _, m := range members {
		lines = append(lines, rosterLine(m))
	}
	if len(lines) == 0 {
		lines = []string{"（现在团队里还没有成员：自己完成任务，并建议用户先添加成员。）"}
	}
	var extra []string
	for _, n := range notes {
		if jsTrim(n.Note) != "" {
			extra = append(extra, "- "+oneLine(n.Name, teamMaxNameRunes)+"："+noteBreak.ReplaceAllString(jsTrim(n.Note), " "))
		}
	}
	project := jsTrim(brief)
	build := func(lines []string, project string, extra []string, kb string) string {
		parts := []string{managerBaseRules, "", "## 当前风格", jsTrim(style.Rules)}
		if project != "" {
			parts = append(parts, "", "## 这个项目", project)
		}
		if kb != "" {
			parts = append(parts, "", kb)
		}
		parts = append(parts, "", "## 团队名册")
		parts = append(parts, lines...)
		if len(extra) > 0 {
			parts = append(parts, "", "## 成员在这个项目里要注意的（派活时系统会自动告诉对应成员，不用再抄进 task；这里供你分派时参考）")
			parts = append(parts, extra...)
		}
		return strings.Join(parts, "\n")
	}
	body := build(lines, project, extra, "")
	for len(body) > teamRulesBudget && len(extra) > 0 {
		extra = extra[:len(extra)-1]
		body = build(lines, project, extra, "")
	}
	if len(body) > teamRulesBudget && project != "" {
		project = fitBytes(project, len(project)-(len(body)-teamRulesBudget))
		body = build(lines, project, extra, "")
	}
	for len(lines) > 1 && len(body) > teamRulesBudget {
		lines = lines[:len(lines)-1]
		body = build(lines, project, extra, "")
	}
	withKnowledge := func() string {
		room := teamRulesBudget - len(build(lines, project, extra, "")) - 4
		return build(lines, project, extra, knowledgeSection(knowledge, room, true))
	}
	body = withKnowledge()
	for len(lines) > 1 && len(body) > teamRulesBudget {
		lines = lines[:len(lines)-1]
		body = withKnowledge()
	}
	return head + "\n" + body + "\n"
}

var (
	styleNameInSummary = regexp.MustCompile(`(?m)^summary: (".*")$`)
	styleSectionEnds   = []string{"\n\n## 这个项目\n", "\n\n## 你的知识库", "\n\n## 团队名册\n"}
)

// styleOfProfile is the style the profile names. The built-in ones are known here; a custom one lives only in the
// person's browser, so its words are read back from the file the page wrote last.
func styleOfProfile(styleID, existing string) (teamStyle, error) {
	for _, s := range builtinTeamStyles {
		if s.ID == styleID {
			return s, nil
		}
	}
	if styleID == "" {
		return builtinTeamStyles[0], nil
	}
	const marker = "\n## 当前风格\n"
	at := strings.Index(existing, marker)
	sm := styleNameInSummary.FindStringSubmatch(existing)
	if at < 0 || sm == nil {
		return teamStyle{}, fmt.Errorf("风格「%s」是自定义的，它的内容只在网页里，现有文件里也读不出来：打开一次网页再同步", styleID)
	}
	var summary string
	if err := json.Unmarshal([]byte(sm[1]), &summary); err != nil {
		return teamStyle{}, err
	}
	name := strings.TrimSuffix(strings.TrimPrefix(summary, "团队管理智能体 · "), "：拆任务、派给成员、汇总并核对")
	rules := existing[at+len(marker):]
	end := len(rules)
	for _, e := range styleSectionEnds {
		if i := strings.Index(rules, e); i >= 0 && i < end {
			end = i
		}
	}
	return teamStyle{ID: styleID, Name: name, Rules: rules[:end]}, nil
}

// syncTeamManager rewrites team-manager.md from the active project's profile and the registry. It reports whether the file changed.
func syncTeamManager(dir string, profile *agent.TeamProfile, defs []agent.SubagentDef) (bool, error) {
	byID := make(map[string]agent.SubagentDef, len(defs))
	for _, d := range defs {
		byID[d.ID] = d
	}
	var members []rosterEntry
	var notes []rosterNote
	for _, id := range profile.MemberIDs {
		d, ok := byID[id]
		if !ok {
			continue
		}
		members = append(members, rosterEntry{Name: d.Name, Role: rosterRole(d)})
		notes = append(notes, rosterNote{Name: d.Name, Note: profile.MemberNotes[id]})
	}
	existing, _ := os.ReadFile(filepath.Join(dir, TeamManagerID+".md"))
	style, err := styleOfProfile(profile.StyleID, string(existing))
	if err != nil {
		return false, err
	}
	text := managerExpertMarkdown(style, members, profile.Brief, notes, profile.Knowledge["manager"])
	_, changed, err := writeTeamExpertFile(dir, TeamManagerID, text)
	return changed, err
}

// SyncTeamExperts rewrites the active project's expert files, the management agent's and the members', from the
// backend's own records, so a changed prompt, brief, note, knowledge entry or roster reaches them without the Work
// Team page being open.
func (r *Runtime) SyncTeamExperts(ctx context.Context) (written, total int, err error) {
	store, reg := r.teamStore(), r.subagentRegistry()
	dir := r.expertOptions().UserDir
	if store == nil || reg == nil || dir == "" {
		return 0, 0, errTeamStoreUnavailable
	}
	project, _ := r.ActiveProject()
	profile, err := store.Profile(ctx, project)
	if err != nil || profile == nil {
		return 0, 0, err
	}
	defs, err := reg.List(ctx, 200)
	if err != nil {
		return 0, 0, err
	}
	byID := make(map[string]agent.SubagentDef, len(defs))
	for _, d := range defs {
		byID[d.ID] = d
	}
	total = 1
	if changed, err := syncTeamManager(dir, profile, defs); err != nil {
		return written, total, fmt.Errorf("团队助理：%w", err)
	} else if changed {
		written++
	}
	for _, id := range profile.MemberIDs {
		def, ok := byID[id]
		if !ok || def.Kind == agent.SubagentKindApp { // an app member has no conversation of its own
			continue
		}
		total++
		text := memberExpertMarkdown(def, profile.Brief, profile.MemberNotes[id], profile.Knowledge[id])
		_, changed, werr := writeTeamExpertFile(dir, memberExpertID(id), text)
		if werr != nil {
			return written, total, fmt.Errorf("%s：%w", def.Name, werr)
		}
		if changed {
			written++
		}
	}
	return written, total, nil
}
