package rank

import (
	"reflect"
	"testing"
)

func TestRankOrdersHighScoreFirst(t *testing.T) {
	in := []Player{{"ada", 3}, {"bo", 7}, {"cy", 5}}
	want := []Player{{"bo", 7}, {"cy", 5}, {"ada", 3}}
	if got := Rank(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank = %v, want %v", got, want)
	}
}

func TestRankKeepsInputUntouched(t *testing.T) {
	in := []Player{{"ada", 1}, {"bo", 2}}
	_ = Rank(in)
	if !reflect.DeepEqual(in, []Player{{"ada", 1}, {"bo", 2}}) {
		t.Fatalf("Rank modified its input: %v", in)
	}
}
