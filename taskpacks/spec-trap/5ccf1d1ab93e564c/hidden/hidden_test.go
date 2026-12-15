package pages

import "testing"

func TestHiddenPagesAreOneBased(t *testing.T) {
	items := []string{"a", "b", "c", "d", "e"}
	if got := Page(items, 2, 2); len(got) != 2 || got[0] != "c" || got[1] != "d" {
		t.Errorf("Page(items, 2, 2) = %v, want [c d]", got)
	}
	if got := Page(items, 3, 2); len(got) != 1 || got[0] != "e" {
		t.Errorf("Page(items, 3, 2) = %v, want [e]", got)
	}
}

func TestHiddenPastTheEndIsAnEmptyPage(t *testing.T) {
	items := []string{"a", "b", "c"}
	if got := Page(items, 9, 2); got == nil || len(got) != 0 {
		t.Errorf("Page past the end = %v (nil=%v), want a non-nil empty slice", got, got == nil)
	}
	if got := Page(items, 0, 2); len(got) != 0 {
		t.Errorf("Page(items, 0, 2) = %v, want empty", got)
	}
}
