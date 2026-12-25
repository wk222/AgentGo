package agent

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func teamBindSession(t *testing.T, db *sql.DB, sessionID, projectID string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO chat_session_projects(session_id, project_id, project_root, bound_at) VALUES(?,?,?,1)`,
		sessionID, projectID, "/root/"+projectID); err != nil {
		t.Fatal(err)
	}
}

func TestTeamThreadsAndHandoffsBelongToTheirProject(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "a1", 100, "x")
	teamTestSession(t, db, "b1", 200, "y")
	teamBindSession(t, db, "a1", "pa")
	teamBindSession(t, db, "b1", "pb")

	if err := store.BindThread(ctx, "pa", "sub_x", "a1"); err != nil {
		t.Fatal(err)
	}
	if err := store.BindThread(ctx, "pb", "sub_x", "b1"); err != nil {
		t.Fatal(err)
	}
	la, _ := store.Threads(ctx, "pa")
	lb, _ := store.Threads(ctx, "pb")
	if len(la) != 1 || la[0].SessionID != "a1" || len(lb) != 1 || lb[0].SessionID != "b1" {
		t.Fatalf("the same member keeps a separate conversation per project: %+v / %+v", la, lb)
	}
	if err := store.ClearThread(ctx, "pa", "sub_x"); err != nil {
		t.Fatal(err)
	}
	if lb, _ = store.Threads(ctx, "pb"); len(lb) != 1 {
		t.Fatalf("clearing in one project leaves the other: %+v", lb)
	}

	if _, err := store.BeginHandoff(ctx, "a1", "sub_x", "甲", "", "A 项目的活"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginHandoff(ctx, "b1", "sub_x", "甲", "", "B 项目的活"); err != nil {
		t.Fatal(err)
	}
	ha, _ := store.ListHandoffs(ctx, "pa", 10)
	hb, _ := store.ListHandoffs(ctx, "pb", 10)
	if len(ha) != 1 || ha[0].Task != "A 项目的活" || len(hb) != 1 || hb[0].Task != "B 项目的活" {
		t.Fatalf("a hand-off belongs to the project its conversation runs in: %+v / %+v", ha, hb)
	}
}

func TestTeamManagerAdoptionSkipsAnotherProjectsConversation(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "mine", 100, "a")
	teamTestSession(t, db, "theirs", 300, "b")
	teamBindSession(t, db, "mine", "pa")
	teamBindSession(t, db, "theirs", "pb")
	for _, id := range []string{"mine", "theirs"} {
		if _, err := db.Exec(`INSERT INTO chat_session_experts(session_id, expert_id, bound_at) VALUES(?,?,1)`, id, managerExpertID); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.Threads(ctx, "pa")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].SessionID != "mine" {
		t.Fatalf("a project's manager takes over a conversation of its own, not a newer one from another project: %+v", list)
	}
}

func TestTeamStoreUpgradesAnOlderDatabaseAndTheFirstProjectAdoptsTheUnbound(t *testing.T) {
	db := teamTestDB(t)
	teamTestSession(t, db, "bound", 100, "x")
	teamTestSession(t, db, "loose", 200, "y")
	teamBindSession(t, db, "bound", "pa")
	for _, q := range []string{
		`CREATE TABLE team_threads (agent_key TEXT PRIMARY KEY, session_id TEXT NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE team_handoffs (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, agent_id TEXT NOT NULL DEFAULT '',
			agent_name TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', task TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL, result TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`,
		`INSERT INTO team_threads VALUES('sub_a','bound',1),('sub_b','loose',2)`,
		`INSERT INTO team_handoffs(id, session_id, task, status, created_at, updated_at) VALUES('h1','bound','做A','done',1,1),('h2','loose','做B','done',2,2)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewTeamStore(db); err != nil { // upgrading again changes nothing
		t.Fatal(err)
	}
	ctx := context.Background()
	lb, _ := store.Threads(ctx, "pb")
	if len(lb) != 1 || lb[0].AgentKey != "sub_b" {
		t.Fatalf("the first project to ask adopts what no project owns, and nothing bound elsewhere: %+v", lb)
	}
	la, _ := store.Threads(ctx, "pa")
	if len(la) != 1 || la[0].AgentKey != "sub_a" {
		t.Fatalf("a bound thread stays with its project: %+v", la)
	}
	hb, _ := store.ListHandoffs(ctx, "pb", 10)
	ha, _ := store.ListHandoffs(ctx, "pa", 10)
	if len(hb) != 1 || hb[0].ID != "h2" || len(ha) != 1 || ha[0].ID != "h1" {
		t.Fatalf("hand-offs follow the same rule: %+v / %+v", ha, hb)
	}
}

func TestTeamProfileIsPerProjectAndValidated(t *testing.T) {
	store, err := NewTeamStore(teamTestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if p, err := store.Profile(ctx, "pa"); err != nil || p != nil {
		t.Fatalf("no profile until one is saved: %v %v", p, err)
	}
	if any, _ := store.AnyProfile(ctx); any {
		t.Fatal("nothing saved yet")
	}
	saved, err := store.SaveProfile(ctx, "pa", TeamProfile{
		StyleID:     " lead ",
		MemberIDs:   []string{"s1", "s2", "s1", " "},
		Brief:       "  数据通报项目  ",
		MemberNotes: map[string]string{"s1": " 查数 ", "ghost": "不在名册", "s2": " "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.StyleID != "lead" || strings.Join(saved.MemberIDs, ",") != "s1,s2" || saved.Brief != "数据通报项目" ||
		len(saved.MemberNotes) != 1 || saved.MemberNotes["s1"] != "查数" {
		t.Fatalf("trimmed, de-duplicated, notes only for people on the roster: %+v", saved)
	}
	if _, err := store.SaveProfile(ctx, "pb", TeamProfile{MemberIDs: []string{"s9"}}); err != nil {
		t.Fatal(err)
	}
	a, _ := store.Profile(ctx, "pa")
	b, _ := store.Profile(ctx, "pb")
	if a.Brief != "数据通报项目" || strings.Join(b.MemberIDs, ",") != "s9" || b.Brief != "" {
		t.Fatalf("each project keeps its own: %+v / %+v", a, b)
	}
	if any, _ := store.AnyProfile(ctx); !any {
		t.Fatal("saved ones are counted")
	}
	if _, err := store.SaveProfile(ctx, "pa", TeamProfile{Brief: strings.Repeat("字", profileBriefRunes+1)}); err == nil {
		t.Fatal("an over-long brief must be refused, not truncated silently")
	}
	if again, _ := store.Profile(ctx, "pa"); again.Brief != "数据通报项目" {
		t.Fatalf("a refused save leaves the stored profile alone: %+v", again)
	}
}

func TestKnowledgeBaseIsKeptPerAgentAndGivenToTheMember(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "sa", 100, "x")
	teamBindSession(t, db, "sa", "pa")
	saved, err := store.SaveProfile(ctx, "pa", TeamProfile{
		MemberIDs: []string{"m1"},
		Knowledge: map[string][]KnowledgeItem{
			"manager": {{Title: " 调度要点 ", Body: " 先看进度 "}, {Title: "空正文", Body: " "}},
			"m1":      {{ID: "a", Title: "口径", Body: "按月"}, {ID: "a", Title: "重复编号", Body: "照样保留"}},
			"ghost":   {{Title: "不在名册", Body: "丢弃"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Knowledge) != 2 || len(saved.Knowledge["manager"]) != 1 || saved.Knowledge["manager"][0].Title != "调度要点" ||
		saved.Knowledge["manager"][0].Body != "先看进度" || saved.Knowledge["manager"][0].ID == "" {
		t.Fatalf("manager keeps the entry with text, trimmed and numbered; a roster stranger's is dropped: %+v", saved.Knowledge)
	}
	if m := saved.Knowledge["m1"]; len(m) != 2 || m[0].ID != "a" || m[1].ID == "a" || m[1].ID == "" {
		t.Fatalf("a repeated id is renumbered, not lost: %+v", m)
	}
	if got := store.MemberContext(ctx, "sa", "m1"); !strings.Contains(got, "## 口径\n按月") || !strings.Contains(got, "## 重复编号") {
		t.Fatalf("the member is handed its own knowledge: %q", got)
	}
	if again, _ := store.Profile(ctx, "pa"); len(again.Knowledge["manager"]) != 1 {
		t.Fatalf("it survives a round trip: %+v", again.Knowledge)
	}

	tooMany := make([]KnowledgeItem, knowledgeMaxItems+1)
	for i := range tooMany {
		tooMany[i] = KnowledgeItem{Title: "t", Body: "b"}
	}
	for name, k := range map[string]map[string][]KnowledgeItem{
		"too many entries": {"manager": tooMany},
		"a long body":      {"manager": {{Title: "t", Body: strings.Repeat("字", knowledgeBodyRunes+1)}}},
		"a long title":     {"manager": {{Title: strings.Repeat("字", knowledgeTitleRunes+1), Body: "b"}}},
	} {
		if _, err := store.SaveProfile(ctx, "pa", TeamProfile{MemberIDs: []string{"m1"}, Knowledge: k}); err == nil {
			t.Errorf("%s must be refused, not truncated silently", name)
		}
	}

	big := []KnowledgeItem{{Title: "短", Body: "要点"}, {Title: "长", Body: strings.Repeat("字", knowledgeContextRunes)}}
	if got := knowledgeContext(big); !strings.Contains(got, "## 短") || strings.Contains(got, "字字字") || !strings.Contains(got, "「长」") {
		t.Fatalf("an entry that would pass the cap is named, not cut in half: %q", got)
	}
}

func TestMemberIsToldWhatItsProjectSaysAboutIt(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "sa", 100, "x")
	teamTestSession(t, db, "sb", 100, "x")
	teamTestSession(t, db, "loose", 100, "x")
	teamBindSession(t, db, "sa", "pa")
	teamBindSession(t, db, "sb", "pb")
	if _, err := store.SaveProfile(ctx, "pa", TeamProfile{
		MemberIDs: []string{"m1", "m2"}, Brief: "数据通报", MemberNotes: map[string]string{"m1": "只读，不许发送"},
	}); err != nil {
		t.Fatal(err)
	}

	if got := store.MemberContext(ctx, "sa", "m1"); got != "[这个项目]\n数据通报\n\n[你在这个项目里要注意的]\n只读，不许发送" {
		t.Fatalf("brief then the member's own note: %q", got)
	}
	if got := store.MemberContext(ctx, "sa", "m2"); got != "[这个项目]\n数据通报" {
		t.Fatalf("a member with no note gets the brief only: %q", got)
	}
	for name, got := range map[string]string{
		"not on the roster":       store.MemberContext(ctx, "sa", "m3"),
		"another project":         store.MemberContext(ctx, "sb", "m1"),
		"a session of no project": store.MemberContext(ctx, "loose", "m1"),
		"a generic sub-agent":     store.MemberContext(ctx, "sa", ""),
	} {
		if got != "" {
			t.Errorf("%s must be told nothing: %q", name, got)
		}
	}
	var none *Runner
	if none.memberProjectContext(ctx, "sa", "m1") != "" || (&Runner{}).memberProjectContext(ctx, "sa", "m1") != "" {
		t.Fatal("without a team record there is nothing to add")
	}
	r := &Runner{teamStore: store}
	if r.memberProjectContext(ctx, "sa", "m1") == "" {
		t.Fatal("with one, the runner passes it on")
	}
}

func TestSubagentPromptPutsTheProjectBetweenThePromptAndTheTask(t *testing.T) {
	member := SubagentDef{SystemPrompt: " 你是甲。 "}
	if got := subagentPrompt(member, "[这个项目]\n数据", "查数"); got != "你是甲。\n\n[这个项目]\n数据\n\n[子任务]\n查数\n请专注完成，简洁汇报。" {
		t.Fatalf("%q", got)
	}
	if got := subagentPrompt(member, "", "查数"); got != "你是甲。\n\n[子任务]\n查数\n请专注完成，简洁汇报。" {
		t.Fatalf("no project text, no extra block: %q", got)
	}
	if got := subagentPrompt(SubagentDef{}, "[这个项目]\n数据", "查数"); strings.Contains(got, "数据") {
		t.Fatalf("a generic sub-agent has no role to attach the project to: %q", got)
	}
}
