package trunc

import "testing"

func TestHiddenCountsRunesNotBytes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{{"h\u00e9llo", 2, "h\u00e9..."}, {"\u4e2d\u6587\u6587\u672c", 3, "\u4e2d\u6587\u6587..."}, {"a\u00e9", 1, "a..."}} {
		if got := Truncate(tc.in, tc.n); got != tc.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestHiddenExactFitGetsNoEllipsis(t *testing.T) {
	if got := Truncate("h\u00e9", 2); got != "h\u00e9" {
		t.Errorf("Truncate = %q, want the text unchanged: no ellipsis at an exact fit", got)
	}
	if got := Truncate("hell", 4); got != "hell" {
		t.Errorf("Truncate = %q, want %q", got, "hell")
	}
}

func TestHiddenNotPositiveN(t *testing.T) {
	for _, n := range []int{0, -1, -5} {
		if got := Truncate("hi", n); got != "hi" {
			t.Errorf("Truncate(%q, %d) = %q, want the input returned unchanged", "hi", n, got)
		}
	}
}
