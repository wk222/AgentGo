package bridge

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"agentgo/internal/agent"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
)

const teamManagerText = "---\nname: 团队助理\nsummary: 拆任务、派给成员、汇总并核对\ncategory: team\n---\n" +
	"你是团队助理：先把任务拆开，再派给合适的成员，最后汇总并核对结果，不要自己包办全部工作。\n"

func TestSaveTeamExpertWritesAnExpertTheNextRunSees(t *testing.T) {
	rt, dir := expertRuntime(t)
	s := &AppService{rt: rt}

	r := s.NewSessionWithExpert("x", "team-manager")
	if r["success"] != false {
		t.Fatalf("no manager file yet, binding to it must be refused: %v", r)
	}

	if out := s.SaveTeamExpert("team-manager", teamManagerText); out["success"] != true {
		t.Fatalf("save: %v", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "experts", "team-manager.md")); err != nil {
		t.Fatalf("the file must be in the user's experts folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "experts", "team-manager.md.tmp")); err == nil {
		t.Fatal("the temporary file must not be left behind")
	}

	r = s.NewSessionWithExpert("团队任务", "team-manager")
	if r["success"] != true {
		t.Fatalf("the saved manager must be an expert: %v", r)
	}
	id := r["id"].(string)

	next := strings.Replace(teamManagerText, "不要自己包办全部工作", "改过之后的规则：每个子任务都要写清验收标准", 1)
	if out := s.SaveTeamExpert("team-manager", next); out["success"] != true {
		t.Fatalf("overwrite: %v", out)
	}
	if block := rt.AgentRunner().ExpertBlock(id); !strings.Contains(block, "改过之后的规则") {
		t.Fatalf("an edited manager must apply to the next message: %q", block)
	}
}

func TestSaveTeamExpertRefusesAFileThatCouldNotLoad(t *testing.T) {
	rt, dir := expertRuntime(t)
	s := &AppService{rt: rt}
	for name, text := range map[string]string{
		"no front matter": "只有正文，没有头部说明，所以不能当作一个专家来读取。",
		"too short":       "---\nname: 团队助理\nsummary: 摘要\n---\n太短\n",
		"no name":         "---\nsummary: 摘要\n---\n" + strings.Repeat("规则", 20) + "\n",
	} {
		if out := s.SaveTeamExpert("team-manager", text); out["success"] != false || out["error"] == "" {
			t.Errorf("%s: must be refused with a reason: %v", name, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "experts", "team-manager.md")); err == nil {
		t.Fatal("a refused file must not be written")
	}
}

func TestSaveTeamExpertWritesAMemberAndRefusesOtherIds(t *testing.T) {
	rt, dir := expertRuntime(t)
	s := &AppService{rt: rt}

	if out := s.SaveTeamExpert("team-m-sub-1a2b3c4d", teamManagerText); out["success"] != true {
		t.Fatalf("a member's file must be written: %v", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "experts", "team-m-sub-1a2b3c4d.md")); err != nil {
		t.Fatalf("the member's file must be in the experts folder: %v", err)
	}
	for _, id := range []string{"software-engineer", "team-m-", "../escape", "team-managerx"} {
		if out := s.SaveTeamExpert(id, teamManagerText); out["success"] != false {
			t.Errorf("id %q is not the team's: must be refused: %v", id, out)
		}
	}
}
func TestTeamProfileIPCSavesForTheProjectThePageReadIt(t *testing.T) {
	rt, _ := expertRuntime(t)
	db, err := sql.Open("sqlite", "file:team_profile_ipc?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := sessions.NewStore(db); err != nil {
		t.Fatal(err)
	}
	store, err := agent.NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	rt.AgentRunner().SetTeamStore(store)
	s := &AppService{rt: rt}

	first := s.GetTeamProfile()
	if first["success"] != true || first["profile"] != (*agent.TeamProfile)(nil) || first["any_profile"] != false {
		t.Fatalf("a project that never saved has no profile: %v", first)
	}
	project := first["project_id"].(string)

	if out := s.SaveTeamProfile(project+"-other", `{"member_ids":["a"]}`); out["success"] != false {
		t.Fatalf("a write for a project that is no longer open must be refused: %v", out)
	}
	if out := s.SaveTeamProfile(project, `{not json`); out["success"] != false {
		t.Fatalf("a malformed profile must be refused: %v", out)
	}
	if out := s.SaveTeamProfile(project, `{"style_id":"steady","member_ids":["a","b"],"brief":"数据通报","member_notes":{"a":"只读"}}`); out["success"] != true {
		t.Fatalf("save: %v", out)
	}
	got := s.GetTeamProfile()
	p, ok := got["profile"].(*agent.TeamProfile)
	if !ok || p == nil || p.Brief != "数据通报" || len(p.MemberIDs) != 2 || p.MemberNotes["a"] != "只读" || got["any_profile"] != true {
		t.Fatalf("what was saved comes back: %v", got)
	}
}

func TestTeamProfileToolChangesTheProjectOfTheConversation(t *testing.T) {
	rt, _ := expertRuntime(t)
	db, err := sql.Open("sqlite", "file:team_profile_tool?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := sessions.NewStore(db); err != nil {
		t.Fatal(err)
	}
	store, err := agent.NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	rt.AgentRunner().SetTeamStore(store)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO chat_session_projects(session_id, project_id, project_root, bound_at) VALUES('s1','pa','/a',1)`); err != nil {
		t.Fatal(err)
	}

	if _, err := rt.ReadTeamProfile(ctx, "s1"); err == nil {
		t.Fatal("a project whose team was never set up has nothing to read")
	}
	if _, err := rt.ReadTeamProfile(ctx, "no-project"); err == nil {
		t.Fatal("a conversation outside any project has no team setup")
	}
	if _, err := store.SaveProfile(ctx, "pa", agent.TeamProfile{StyleID: "steady", MemberIDs: []string{"m1", "m2"}, Brief: "旧设定"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamBrief(ctx, "s1", "新设定"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamMemberNote(ctx, "s1", "m2", "只读"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamMemberNote(ctx, "s1", "m9", "x"); err == nil {
		t.Fatal("a note for someone who is not on the roster must be refused")
	}
	got, _ := store.Profile(ctx, "pa")
	if got.Brief != "新设定" || got.MemberNotes["m2"] != "只读" || len(got.MemberIDs) != 2 || got.StyleID != "steady" {
		t.Fatalf("the change lands in the conversation's project and keeps the rest: %+v", got)
	}
	if _, err := rt.SetTeamMemberNote(ctx, "s1", "m2", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Profile(ctx, "pa"); len(got.MemberNotes) != 0 {
		t.Fatalf("an empty note clears it: %+v", got.MemberNotes)
	}

	// knowledge: a new title adds, the same title replaces in place, the manager has its own base, the rest stays
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "m2", "复核口径", "第一版"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "m2", "通报口径", "只写事实"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "m2", "复核口径", "第二版"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "manager", "总则", "先取数后通报"); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Profile(ctx, "pa")
	items := got.Knowledge["m2"]
	if len(items) != 2 || items[0].Title != "复核口径" || items[0].Body != "第二版" || items[1].Body != "只写事实" || items[0].ID == "" || items[0].ID == items[1].ID {
		t.Fatalf("same title replaces in place: %+v", items)
	}
	if len(got.Knowledge["manager"]) != 1 || got.Brief != "新设定" || got.StyleID != "steady" {
		t.Fatalf("manager's base is separate and the rest is kept: %+v", got)
	}
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "m9", "x", "y"); err == nil {
		t.Fatal("knowledge for someone who is not on the roster must be refused")
	}
	if _, err := rt.RemoveTeamKnowledge(ctx, "s1", "m2", "没有的标题"); err == nil || !strings.Contains(err.Error(), "复核口径") {
		t.Fatalf("removing an unknown title says what exists: %v", err)
	}
	if _, err := rt.RemoveTeamKnowledge(ctx, "s1", "m2", "复核口径"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RemoveTeamKnowledge(ctx, "s1", "m2", "通报口径"); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Profile(ctx, "pa"); len(got.Knowledge["m2"]) != 0 || len(got.Knowledge["manager"]) != 1 {
		t.Fatalf("remove deletes only that entry: %+v", got.Knowledge)
	}
}
func TestExtensionHostProjectOfFollowsTheConversationThenTheOpenProject(t *testing.T) {
	rt, _ := expertRuntime(t)
	db, err := sql.Open("sqlite", "file:ext_project_of?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := sessions.NewStore(db); err != nil {
		t.Fatal(err)
	}
	store, err := agent.NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	rt.AgentRunner().SetTeamStore(store)
	if _, err := db.Exec(`INSERT INTO chat_session_projects(session_id, project_id, project_root, bound_at) VALUES('s1','pa','/a',1)`); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.activeProjectID = "open"
	rt.mu.Unlock()
	host := &extensionHost{rt: rt}

	if got := host.ProjectOf(governance.WithSessionID(context.Background(), "s1")); got != "pa" {
		t.Fatalf("a bound conversation answers with its project, got %q", got)
	}
	if got := host.ProjectOf(governance.WithSessionID(context.Background(), "member-session")); got != "open" {
		t.Fatalf("a conversation bound to none belongs to the open project, got %q", got)
	}
	if got := host.ProjectOf(context.Background()); got != "open" {
		t.Fatalf("no conversation at all: the open project, got %q", got)
	}
	if got := (&extensionHost{}).ProjectOf(context.Background()); got != "" {
		t.Fatalf("no runtime, no project, got %q", got)
	}
}

// teamToolRuntime is a runtime over a team store with one project ("pa", conversation "s1") whose team has members m1 and m2.
func teamToolRuntime(t *testing.T, name string) (*Runtime, *agent.TeamStore, *sql.DB) {
	t.Helper()
	rt, _ := expertRuntime(t)
	db, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := sessions.NewStore(db); err != nil {
		t.Fatal(err)
	}
	store, err := agent.NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	rt.AgentRunner().SetTeamStore(store)
	if _, err := db.Exec(`INSERT INTO chat_session_projects(session_id, project_id, project_root, bound_at) VALUES('s1','pa','/a',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProfile(context.Background(), "pa", agent.TeamProfile{MemberIDs: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	return rt, store, db
}

func TestKnowledgeWriteAnswersWithAReceiptReadBackFromTheStore(t *testing.T) {
	rt, _, _ := teamToolRuntime(t, "knowledge_receipt")
	ctx := context.Background()

	res, err := rt.SetTeamKnowledge(ctx, "s1", "m2", "复核口径", "第一版")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := res.(knowledgeReceipt)
	if !ok || got.Action != "set_knowledge" || got.Agent != "m2" || got.Title != "复核口径" || got.Replaced || got.StoredRune != 3 ||
		len(got.Titles) != 1 || got.Titles[0] != "复核口径" || got.Verified == "" {
		t.Fatalf("a new entry is reported as added, with the titles the store holds now: %+v", res)
	}
	res, _ = rt.SetTeamKnowledge(ctx, "s1", "m2", "通报口径", "只写事实")
	res, _ = rt.SetTeamKnowledge(ctx, "s1", "m2", "复核口径", "第二版")
	got = res.(knowledgeReceipt)
	if !got.Replaced || len(got.Titles) != 2 {
		t.Fatalf("the same title is reported as replaced: %+v", got)
	}
	res, err = rt.RemoveTeamKnowledge(ctx, "s1", "m2", "通报口径")
	if err != nil {
		t.Fatal(err)
	}
	got = res.(knowledgeReceipt)
	if got.Action != "remove_knowledge" || len(got.Titles) != 1 || got.Titles[0] != "复核口径" {
		t.Fatalf("a removal reports what is left: %+v", got)
	}
}

// A write the store silently does not keep must come back as an error, not as a success the model then repeats to the person.
func TestKnowledgeWriteThatDoesNotStickIsAnErrorNotASuccess(t *testing.T) {
	rt, store, db := teamToolRuntime(t, "knowledge_not_sticking")
	ctx := context.Background()
	if _, err := rt.SetTeamKnowledge(ctx, "s1", "m1", "旧条目", "旧正文"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER undo_write AFTER UPDATE OF data ON team_profiles WHEN NEW.data != OLD.data
		BEGIN UPDATE team_profiles SET data = OLD.data WHERE project_id = NEW.project_id; END`); err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() (any, error){
		"set":    func() (any, error) { return rt.SetTeamKnowledge(ctx, "s1", "m1", "新条目", "新正文") },
		"remove": func() (any, error) { return rt.RemoveTeamKnowledge(ctx, "s1", "m1", "旧条目") },
		"brief":  func() (any, error) { return rt.SetTeamBrief(ctx, "s1", "新设定") },
		"note":   func() (any, error) { return rt.SetTeamMemberNote(ctx, "s1", "m1", "备注") },
	} {
		res, err := call()
		if err == nil || !strings.Contains(err.Error(), "回读") {
			t.Fatalf("%s: a change that is not in the read-back must be refused, got %v / %v", name, res, err)
		}
	}
	got, _ := store.Profile(ctx, "pa")
	if len(got.Knowledge["m1"]) != 1 || got.Knowledge["m1"][0].Title != "旧条目" || got.Brief != "" {
		t.Fatalf("the store still holds what it held: %+v", got)
	}
}

// The model may issue several team_profile calls at once; each one's entry must survive the others.
func TestConcurrentKnowledgeWritesDoNotOverwriteEachOther(t *testing.T) {
	rt, store, _ := teamToolRuntime(t, "knowledge_concurrent")
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			owner := []string{"m1", "m2", "manager"}[i%3]
			if _, err := rt.SetTeamKnowledge(ctx, "s1", owner, fmt.Sprintf("条目%d", i), fmt.Sprintf("正文%d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	got, _ := store.Profile(ctx, "pa")
	if n := len(got.Knowledge["m1"]) + len(got.Knowledge["m2"]) + len(got.Knowledge["manager"]); n != 12 {
		t.Fatalf("12 simultaneous writes must leave 12 entries, found %d: %+v", n, got.Knowledge)
	}
}