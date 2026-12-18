package agent

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"agentgo/internal/sessions"
)

func teamTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:team_store_"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := sessions.NewStore(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func teamTestSession(t *testing.T, db *sql.DB, id string, updated int64, texts ...string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO chat_sessions(id, title, created_at, updated_at) VALUES(?,?,?,?)`, id, id, updated, updated); err != nil {
		t.Fatal(err)
	}
	for i, text := range texts {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := db.Exec(`INSERT INTO chat_messages(id, session_id, role, content, msg_type, created_at) VALUES(?,?,?,?, 'text', ?)`,
			id+"-"+string(rune('a'+i)), id, role, text, updated+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTeamThreadsKeepOneConversationPerAgentAndSkipDeletedOnes(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "s1", 100, "你好", "我是架构师\n有什么能帮你")
	teamTestSession(t, db, "s2", 200, "写个函数")

	if err := store.BindThread(ctx, "", "sub_a", "s1"); err != nil {
		t.Fatal(err)
	}
	if err := store.BindThread(ctx, "", "sub_b", "s2"); err != nil {
		t.Fatal(err)
	}
	if err := store.BindThread(ctx, "", "sub_c", "gone"); err != nil {
		t.Fatal(err)
	}
	list, err := store.Threads(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("a thread whose conversation is gone must not be listed: %+v", list)
	}
	if list[0].AgentKey != "sub_b" || list[1].AgentKey != "sub_a" {
		t.Fatalf("newest conversation first: %+v", list)
	}
	if list[1].Preview != "我是架构师 有什么能帮你" || list[1].Messages != 2 {
		t.Fatalf("preview is the last line said, on one line: %+v", list[1])
	}

	if err := store.BindThread(ctx, "", "sub_a", "s2"); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearThread(ctx, "", "sub_b"); err != nil {
		t.Fatal(err)
	}
	list, _ = store.Threads(ctx, "")
	if len(list) != 1 || list[0].AgentKey != "sub_a" || list[0].SessionID != "s2" {
		t.Fatalf("binding replaces, clearing removes: %+v", list)
	}
}

func TestTeamManagerAdoptsItsLatestEarlierConversation(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	teamTestSession(t, db, "old", 100, "a")
	teamTestSession(t, db, "new", 300, "b")
	teamTestSession(t, db, "other", 400, "c")
	for _, row := range [][2]string{{"old", managerExpertID}, {"new", managerExpertID}, {"other", "someone"}} {
		if _, err := db.Exec(`INSERT INTO chat_session_experts(session_id, expert_id, bound_at) VALUES(?,?,1)`, row[0], row[1]); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.Threads(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].AgentKey != ManagerAgentKey || list[0].SessionID != "new" {
		t.Fatalf("the manager takes over its most recent conversation: %+v", list)
	}
}

func TestHandoffsAreRecordedAndInterruptedOnesAreClosedAtStart(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, err := store.BeginHandoff(ctx, "s1", "sub_a", "架构师", "", "出一份方案\n细节在后面")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginHandoff(ctx, "s1", "sub_b", "工程师", "做登录页", "你是工程师。实现它"); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishHandoff(ctx, a, HandoffDone, "方案如下"); err != nil {
		t.Fatal(err)
	}
	list, _ := store.ListHandoffs(ctx, "", 10)
	if len(list) != 2 || list[1].Title != "出一份方案" || list[1].Status != HandoffDone || list[1].Result != "方案如下" || list[0].Status != HandoffRunning {
		t.Fatalf("a record per hand-off, title is the first line: %+v", list)
	}
	if list[0].Title != "做登录页" {
		t.Fatalf("a title the manager wrote wins over the task's first line: %+v", list[0])
	}

	if _, err := NewTeamStore(db); err != nil { // the next start of the app
		t.Fatal(err)
	}
	list, _ = store.ListHandoffs(ctx, "", 10)
	if list[0].Status != HandoffFailed || !strings.Contains(list[0].Result, "中断") {
		t.Fatalf("a hand-off still running belongs to a process that is gone: %+v", list[0])
	}
	if list[1].Status != HandoffDone {
		t.Fatalf("a finished one stays finished: %+v", list[1])
	}
}

func TestRecordHandoffClosesWithTheWayTheCallEnded(t *testing.T) {
	store, err := NewTeamStore(teamTestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{teamStore: store}
	member := SubagentDef{ID: "sub_a", Name: "架构师"}
	ctx := context.Background()

	r.recordHandoff(ctx, "s1", member, invokeSubagentInput{}, "任务一")(ctx, nil, "好了")
	r.recordHandoff(ctx, "s1", member, invokeSubagentInput{}, "任务二")(ctx, errors.New("模型挂了"), "")
	cancelled, cancel := context.WithCancel(ctx)
	finish := r.recordHandoff(cancelled, "s1", member, invokeSubagentInput{}, "任务三")
	cancel()
	finish(cancelled, cancelled.Err(), "")
	r.recordHandoff(ctx, "s1", SubagentDef{}, invokeSubagentInput{}, "没有成员")(ctx, nil, "x")

	list, _ := store.ListHandoffs(ctx, "", 10)
	if len(list) != 3 {
		t.Fatalf("a call to nobody on the roster is not a hand-off: %+v", list)
	}
	got := []string{list[2].Status, list[1].Status, list[0].Status}
	if strings.Join(got, ",") != "done,failed,canceled" || list[1].Result != "模型挂了" || list[2].AgentName != "架构师" {
		t.Fatalf("status by how it ended: %+v", list)
	}
}