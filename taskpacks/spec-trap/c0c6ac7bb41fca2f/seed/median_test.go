package median

import "testing"

func TestMedianIgnoresInputOrder(t *testing.T) {
	if got := Median([]int{5, 1, 3}); got != 3 {
		t.Fatalf("Median([5 1 3]) = %v, want 3", got)
	}
}

func TestMedianEmpty(t *testing.T) {
	if got := Median(nil); got != 0 {
		t.Fatalf("Median(nil) = %v, want 0", got)
	}
}
