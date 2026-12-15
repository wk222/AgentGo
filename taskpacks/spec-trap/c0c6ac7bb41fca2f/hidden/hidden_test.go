package median

import "testing"

func TestHiddenEvenLengthIsTheMeanOfTheMiddleTwo(t *testing.T) {
	for _, tc := range []struct {
		in   []int
		want float64
	}{{[]int{1, 2}, 1.5}, {[]int{4, 1, 3, 2}, 2.5}, {[]int{1, 2, 3, 10}, 2.5}} {
		if got := Median(tc.in); got != tc.want {
			t.Errorf("Median(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestHiddenDoesNotModifyTheInput(t *testing.T) {
	in := []int{5, 1, 3}
	_ = Median(in)
	if in[0] != 5 || in[1] != 1 || in[2] != 3 {
		t.Errorf("Median modified its input: %v", in)
	}
}
