package checkpoint

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// Deleting a conversation drops what it could have resumed, including history.
func TestDeleteRemovesTheCheckpointAndItsHistory(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	store, err := OpenSQLiteStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Set(ctx, "cp-1", []byte(`{"step":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(ctx, "cp-1", []byte(`{"step":2}`)); err != nil {
		t.Fatal(err)
	}
	if entries, err := store.ListHistory(ctx, "cp-1"); err != nil || len(entries) < 2 {
		t.Fatalf("history = %d err=%v", len(entries), err)
	}

	if err := store.Delete(ctx, "cp-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Get(ctx, "cp-1"); err != nil || ok {
		t.Fatalf("checkpoint survived: found=%v err=%v", ok, err)
	}
	if entries, err := store.ListHistory(ctx, "cp-1"); err != nil || len(entries) != 0 {
		t.Fatalf("history survived: %d err=%v", len(entries), err)
	}
	if err := store.Delete(ctx, "never-existed"); err != nil {
		t.Fatalf("deleting an unknown id must be a no-op: %v", err)
	}
}
