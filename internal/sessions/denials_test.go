package sessions

import (
	"context"
	"slices"
	"testing"
)

func TestDenialsAreKeptInFirstSeenOrderWithoutDuplicates(t *testing.T) {
	s, _ := deletionStore(t)
	ctx := context.Background()
	for _, names := range [][]string{{"execute_bash", "git_push"}, {"git_push", "run_script"}, {" ", ""}} {
		if err := s.AddDenials(ctx, " react-1 ", names); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDenials(ctx, "   ", []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDenials(ctx, "react-2", []string{"create_tool"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDenials(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"execute_bash", "git_push", "run_script"}; !slices.Equal(got["react-1"], want) {
		t.Fatalf("react-1 = %v, want %v", got["react-1"], want)
	}
	if !slices.Equal(got["react-2"], []string{"create_tool"}) || len(got) != 2 {
		t.Fatalf("lists of other sessions: %v", got)
	}
}
