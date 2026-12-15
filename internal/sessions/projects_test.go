package sessions

import (
	"context"
	"database/sql"
	"testing"

	agentdb "agentgo/internal/db"

	_ "modernc.org/sqlite"
)

func newProjectStore(t *testing.T) *Store {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := agentdb.Configure(conn); err != nil {
		t.Fatal(err)
	}
	store, err := Open(conn)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestSessionProjectBinding(t *testing.T) {
	ctx := context.Background()
	store := newProjectStore(t)
	sess, err := store.Create(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}

	// An unbound session reads as "no project", not as an error.
	ref, err := store.Project(ctx, sess.ID)
	if err != nil {
		t.Fatalf("project of a new session: %v", err)
	}
	if ref != (ProjectRef{}) {
		t.Fatalf("a new session is bound to %+v", ref)
	}
	if got, err := store.Get(ctx, sess.ID); err != nil || got.ProjectID != "" || got.ProjectRoot != "" {
		t.Fatalf("Get = %+v err=%v, want no project", got, err)
	}

	if err := store.SetProject(ctx, sess.ID, "proj_1", `D:\code\one`); err != nil {
		t.Fatalf("set project: %v", err)
	}
	ref, _ = store.Project(ctx, sess.ID)
	if ref.ProjectID != "proj_1" || ref.ProjectRoot != `D:\code\one` {
		t.Fatalf("project = %+v", ref)
	}
	got, err := store.Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProjectID != "proj_1" || got.ProjectRoot != `D:\code\one` {
		t.Fatalf("Get project = %q / %q", got.ProjectID, got.ProjectRoot)
	}
	list, err := store.List(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ProjectID != "proj_1" || list[0].ProjectRoot != `D:\code\one` {
		t.Fatalf("List = %+v", list)
	}

	// Rebinding replaces both fields; clearing removes the row.
	if err := store.SetProject(ctx, sess.ID, "proj_2", `D:\code\two`); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	if ref, _ = store.Project(ctx, sess.ID); ref.ProjectID != "proj_2" || ref.ProjectRoot != `D:\code\two` {
		t.Fatalf("after rebind = %+v", ref)
	}
	if err := store.SetProject(ctx, sess.ID, "", ""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if ref, _ = store.Project(ctx, sess.ID); ref != (ProjectRef{}) {
		t.Fatalf("after clear = %+v", ref)
	}
	if err := store.SetProject(ctx, "  ", "proj_1", "root"); err == nil {
		t.Fatal("an empty session id was accepted")
	}
}

func TestProjectRefsBatch(t *testing.T) {
	ctx := context.Background()
	store := newProjectStore(t)
	a, _ := store.Create(ctx, "A")
	b, _ := store.Create(ctx, "B")
	c, _ := store.Create(ctx, "C")
	if err := store.SetProject(ctx, a.ID, "proj_a", "/a"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProject(ctx, c.ID, "proj_c", "/c"); err != nil {
		t.Fatal(err)
	}

	refs, err := store.ProjectRefs(ctx, []string{a.ID, b.ID, c.ID, "", a.ID, "sess_missing"})
	if err != nil {
		t.Fatalf("refs: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs has %d entries, want 2: %+v", len(refs), refs)
	}
	if refs[a.ID].ProjectID != "proj_a" || refs[c.ID].ProjectRoot != "/c" {
		t.Fatalf("refs = %+v", refs)
	}
	if _, ok := refs[b.ID]; ok {
		t.Fatal("an unbound session appears in the map")
	}
	if refs, err = store.ProjectRefs(ctx, nil); err != nil || len(refs) != 0 {
		t.Fatalf("refs of nothing = %+v err=%v", refs, err)
	}
}

func TestForkKeepsTheProject(t *testing.T) {
	ctx := context.Background()
	store := newProjectStore(t)
	src, err := store.Create(ctx, "源")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProject(ctx, src.ID, "proj_1", `D:\code\one`); err != nil {
		t.Fatal(err)
	}

	out, err := store.ForkSession(ctx, src.ID, "分叉")
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	if out.Session.ProjectID != "proj_1" || out.Session.ProjectRoot != `D:\code\one` {
		t.Fatalf("fork result = %q / %q", out.Session.ProjectID, out.Session.ProjectRoot)
	}
	ref, err := store.Project(ctx, out.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ref.ProjectID != "proj_1" || ref.ProjectRoot != `D:\code\one` {
		t.Fatalf("fork binding = %+v", ref)
	}

	// A fork of an unbound session stays unbound.
	loose, _ := store.Create(ctx, "游离")
	out, err = store.ForkSession(ctx, loose.ID, "分叉2")
	if err != nil {
		t.Fatalf("fork unbound: %v", err)
	}
	if ref, _ = store.Project(ctx, out.Session.ID); ref != (ProjectRef{}) {
		t.Fatalf("fork of an unbound session is bound to %+v", ref)
	}
}
