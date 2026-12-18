package tools

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"agentgo/internal/governance"
)

func TestMemberOfSession(t *testing.T) {
	for sid, want := range map[string]string{
		"sess_1:sub:工程师":    "工程师",
		"sess_1:sub:工程师~2":  "工程师",
		"sess_1:sub":        unnamedMember,
		"sess_1:sub~3":      unnamedMember,
		"sess_1":            "",
		"desktop":           "",
		"sess_substitute":   "",
		"sess_1:subtle:abc": "",
	} {
		if got := MemberOfSession(sid); got != want {
			t.Errorf("MemberOfSession(%q) = %q, want %q", sid, got, want)
		}
	}
}

const memberToolJSON = `{"tool_name":"%s","description":"算百分比","parameters":"{}","code":"print(1)"}`

func makeTool(t *testing.T, reg *Registry, session, name string) {
	t.Helper()
	ctx := governance.WithSessionID(context.Background(), session)
	out, err := reg.InvokeJSON(ctx, "create_tool", strings.Replace(memberToolJSON, "%s", name, 1))
	if err != nil || !strings.Contains(out, `"success":true`) {
		t.Fatalf("create %s: %v %s", name, err, out)
	}
}

func TestToolsCreatedInAMembersConversationAreMarkedAndOnlyThoseAreDeletable(t *testing.T) {
	store, reg := newDynStoreAndRegistry(t)
	if err := registerCreateTool(reg, store, nil, func(def DynamicToolDef) error { return reg.RegisterDynamicTool(def) }); err != nil {
		t.Fatal(err)
	}
	makeTool(t, reg, "mgr:sub:工程师", "member_pct")
	makeTool(t, reg, "mgr", "manager_pct")

	if d, err := store.Get("member_pct"); err != nil || d.CreatedBy != "工程师" {
		t.Fatalf("a tool made in a member's conversation carries the member: %+v %v", d, err)
	}
	if d, err := store.Get("manager_pct"); err != nil || d.CreatedBy != "" {
		t.Fatalf("a tool made anywhere else carries no mark: %+v %v", d, err)
	}
	listed, err := ListMemberTools(store)
	if err != nil || len(listed) != 1 || listed[0].Name != "member_pct" {
		t.Fatalf("only the member's tool is listed: %+v %v", listed, err)
	}

	if err := DeleteMemberTool(store, reg, "manager_pct"); err == nil || !strings.Contains(err.Error(), "不是成员自制") {
		t.Fatalf("a tool nobody marked as a member's must be refused: %v", err)
	}
	if _, ok := reg.Get("manager_pct"); !ok {
		t.Error("a refused delete must leave the tool registered")
	}
	if err := DeleteMemberTool(store, reg, "execute_bash"); err == nil {
		t.Error("a built-in is never deletable")
	}
	if err := DeleteMemberTool(store, reg, "no_such_tool"); err == nil || !strings.Contains(err.Error(), "没有找到") {
		t.Errorf("an unknown tool is an error: %v", err)
	}

	if err := DeleteMemberTool(store, reg, "member_pct"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := reg.Get("member_pct"); ok || reg.IsDynamicCompiled("member_pct") {
		t.Error("the registry must forget a deleted tool")
	}
	if _, err := store.Get("member_pct"); err == nil {
		t.Error("the store must forget a deleted tool")
	}
	if err := DeleteMemberTool(store, reg, "member_pct"); err == nil {
		t.Error("deleting twice is an error, not a silent success")
	}
}

// A database from before the mark existed must open, and its tools are nobody's: not deletable from here.
func TestDynamicStoreAddsTheCreatorColumnToAnOlderDatabase(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE dynamic_tools (name TEXT PRIMARY KEY, description TEXT NOT NULL, parameters TEXT, code TEXT, usage_guide TEXT, created_at INTEGER NOT NULL, env_vars TEXT);
		INSERT INTO dynamic_tools(name, description, parameters, code, usage_guide, created_at) VALUES('old_tool','d','{}','print(1)','',1)`); err != nil {
		t.Fatal(err)
	}
	store, err := NewDynamicStore(db)
	if err != nil {
		t.Fatalf("an older database must be brought up to date: %v", err)
	}
	if d, err := store.Get("old_tool"); err != nil || d.CreatedBy != "" {
		t.Fatalf("%+v %v", d, err)
	}
	if err := DeleteMemberTool(store, NewRegistry(), "old_tool"); err == nil {
		t.Error("a tool from before the mark existed has no member to blame, so it is not deletable here")
	}
}
