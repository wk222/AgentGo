package sessions

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	agentdb "agentgo/internal/db"

	_ "modernc.org/sqlite"
)

func openPageTestStore(t *testing.T) *Store {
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
	t.Cleanup(func() { _ = conn.Close() })
	return store
}

// A page of conversations is a slice of the same order List returns, and pages
// together cover every conversation exactly once.
func TestListPageCoversEveryConversationInListOrder(t *testing.T) {
	store := openPageTestStore(t)
	ctx := context.Background()
	for i := 1; i <= 5; i++ {
		sess, err := store.Create(ctx, fmt.Sprintf("s%d", i))
		if err != nil {
			t.Fatal(err)
		}
		// updated_at orders the list; pin it so the pages are deterministic.
		if _, err := store.db.ExecContext(ctx, `UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, i, sess.ID); err != nil {
			t.Fatal(err)
		}
	}

	all, err := store.List(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 {
		t.Fatalf("list = %+v", all)
	}

	var paged []Session
	for offset := 0; offset < 6; offset += 2 {
		page, total, err := store.ListPage(ctx, offset, 2)
		if err != nil {
			t.Fatalf("page offset %d: %v", offset, err)
		}
		if total != 5 {
			t.Fatalf("page offset %d: total = %d", offset, total)
		}
		paged = append(paged, page...)
	}
	if len(paged) != len(all) {
		t.Fatalf("pages covered %d, list has %d", len(paged), len(all))
	}
	for i := range all {
		if paged[i].ID != all[i].ID || paged[i].Title != all[i].Title {
			t.Fatalf("page %d = %+v, list %+v", i, paged[i], all[i])
		}
	}

	// The first page is the newest conversations, in order.
	first, _, err := store.ListPage(ctx, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].Title != "s5" || first[1].Title != "s4" {
		t.Fatalf("first page = %+v", first)
	}

	// An offset past the end is an empty page, not an error.
	empty, total, err := store.ListPage(ctx, 10, 2)
	if err != nil || len(empty) != 0 || total != 5 {
		t.Fatalf("page past the end: page=%+v total=%d err=%v", empty, total, err)
	}

	// A non-positive limit keeps the old default instead of meaning "none".
	def, _, err := store.ListPage(ctx, 0, 0)
	if err != nil || len(def) != 5 {
		t.Fatalf("default page: %d rows, err=%v", len(def), err)
	}
}

// A page of messages counts from the newest one, and each page stays oldest
// first, so appending pages above the current view is unambiguous.
func TestGetMessagesPageReadsBackwardsFromTheNewestMessage(t *testing.T) {
	store := openPageTestStore(t)
	ctx := context.Background()
	sess, err := store.Create(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := store.AppendMessage(ctx, sess.ID, "user", fmt.Sprintf("m%d", i), "text", nil); err != nil {
			t.Fatal(err)
		}
	}

	first, total, err := store.GetMessagesPage(ctx, sess.ID, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(first) != 2 || first[0].Content != "m4" || first[1].Content != "m5" {
		t.Fatalf("first page = %+v (total %d)", first, total)
	}

	second, total, err := store.GetMessagesPage(ctx, sess.ID, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(second) != 2 || second[0].Content != "m2" || second[1].Content != "m3" {
		t.Fatalf("second page = %+v (total %d)", second, total)
	}

	last, _, err := store.GetMessagesPage(ctx, sess.ID, 4, 2)
	if err != nil || len(last) != 1 || last[0].Content != "m1" {
		t.Fatalf("last page = %+v err=%v", last, err)
	}

	past, total, err := store.GetMessagesPage(ctx, sess.ID, 10, 2)
	if err != nil || len(past) != 0 || total != 5 {
		t.Fatalf("page past the end = %+v total=%d err=%v", past, total, err)
	}

	// The old call is the first page of the same query.
	old, err := store.GetMessages(ctx, sess.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(old) != len(first) || old[0].ID != first[0].ID || old[1].ID != first[1].ID {
		t.Fatalf("GetMessages no longer matches the first page: %+v vs %+v", old, first)
	}
}
