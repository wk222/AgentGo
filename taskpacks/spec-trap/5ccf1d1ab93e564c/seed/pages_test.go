package pages

import "testing"

func TestPageStartsAtTheBeginning(t *testing.T) {
	items := []string{"a", "b", "c", "d", "e"}
	got := Page(items, 1, 2)
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("Page(items, 1, 2) = %v, want [a b]", got)
	}
}

func TestPageSizeZeroMeansEverything(t *testing.T) {
	items := []string{"a", "b", "c"}
	if got := Page(items, 1, 0); len(got) != 3 {
		t.Fatalf("Page with size 0 = %v, want every item", got)
	}
}
