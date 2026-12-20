package agent

import (
	"context"
	"slices"
	"testing"
)

// A conversation started without a shell stays without it after the process restarts: a second Runner on the same
// sessions DB, with a fresh context, still hides the tool; another conversation is unaffected.
func TestDeniedToolsSurviveARestart(t *testing.T) {
	st := openModeTestStore(t)

	r1 := &Runner{}
	r1.SetSessionsStore(st)
	started := WithDeniedTools(context.Background(), "execute_bash", "git_push")
	if got := SessionModeFromContext(r1.withSessionMode(started, "react-1")); !got.Denies("execute_bash") || !got.Denies("git_push") {
		t.Fatalf("the first run lost the denial: %+v", got)
	}
	r1.withSessionMode(WithDeniedTools(context.Background(), "execute_bash"), "react-2")

	r2 := &Runner{}
	r2.SetSessionsStore(st)
	for _, ctx := range []context.Context{
		context.Background(),
		WithSessionMode(context.Background(), SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}),
	} {
		got := SessionModeFromContext(r2.withSessionMode(ctx, "react-1"))
		if !got.Denies("execute_bash") || !got.Denies("git_push") {
			t.Fatalf("the restarted runner handed tools back: %+v", got)
		}
	}
	if got := SessionModeFromContext(r2.withSessionMode(context.Background(), "react-2")); !got.Denies("execute_bash") || got.Denies("git_push") {
		t.Fatalf("react-2 should keep exactly its own list: %+v", got)
	}
	if got := SessionModeFromContext(r2.withSessionMode(context.Background(), "someone-else")); got.Denies("execute_bash") {
		t.Fatalf("a conversation never started restricted inherited the list: %+v", got)
	}

	saved, err := st.LoadDenials(context.Background())
	if err != nil || !slices.Equal(saved["react-1"], []string{"execute_bash", "git_push"}) {
		t.Fatalf("stored lists: %v %v", saved, err)
	}
}

// Only newly added names are written, and a runner without a store keeps working from memory alone.
func TestDenialsPersistOnlyWhatIsNew(t *testing.T) {
	var d sessionDenials
	if _, added := d.remember("s", []string{"a", "b"}); !slices.Equal(added, []string{"a", "b"}) {
		t.Fatalf("added = %v", added)
	}
	if _, added := d.remember("s", []string{"b", "c"}); !slices.Equal(added, []string{"c"}) {
		t.Fatalf("added = %v", added)
	}
	d.restore(map[string][]string{"s": {"a", "z"}, "t": {"q"}})
	if all, _ := d.remember("s", nil); !slices.Equal(all, []string{"a", "b", "c", "z"}) {
		t.Fatalf("after restore: %v", all)
	}
	r := &Runner{}
	if got := SessionModeFromContext(r.withSessionMode(WithDeniedTools(context.Background(), "x"), "s")); !got.Denies("x") {
		t.Fatalf("no store: %+v", got)
	}
}
