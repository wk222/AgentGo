// Package median measures the middle of a list of numbers.
package median

import "sort"

// Median returns the middle value of xs. For an odd number of values it is the
// one in the middle after sorting. For an even number it is the mean of the two
// middle ones, so it can be fractional. Median of an empty list is 0. The input
// is not modified.
func Median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int(nil), xs...)
	sort.Ints(s)
	n := len(s)
	if n%2 == 1 {
		return float64(s[n/2])
	}
	return float64(s[n/2-1]+s[n/2]) / 2
}
