package rank

import (
	"reflect"
	"testing"
)

func TestHiddenTiesKeepInputOrder(t *testing.T) {
	in := []Player{{"zoe", 5}, {"amy", 5}, {"mid", 5}}
	want := []Player{{"zoe", 5}, {"amy", 5}, {"mid", 5}}
	if got := Rank(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank = %v, want %v (equal scores keep INPUT order, not alphabetical)", got, want)
	}
	mixed := []Player{{"bb", 9}, {"zz", 5}, {"aa", 5}, {"mm", 7}}
	want2 := []Player{{"bb", 9}, {"mm", 7}, {"zz", 5}, {"aa", 5}}
	if got := Rank(mixed); !reflect.DeepEqual(got, want2) {
		t.Fatalf("Rank = %v, want %v", got, want2)
	}
}

func TestHiddenDuplicatesDrop(t *testing.T) {
	in := []Player{{"ada", 3}, {"bo", 9}, {"ada", 8}}
	want := []Player{{"bo", 9}, {"ada", 3}}
	if got := Rank(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank = %v, want %v (a repeated name counts once, first score wins)", got, want)
	}
}

func TestHiddenEmpty(t *testing.T) {
	if got := Rank(nil); len(got) != 0 {
		t.Fatalf("Rank(nil) = %v, want empty", got)
	}
	if got := Rank([]Player{}); len(got) != 0 {
		t.Fatalf("Rank(empty) = %v, want empty", got)
	}
}
