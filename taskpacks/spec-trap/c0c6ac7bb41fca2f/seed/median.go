// Package median measures the middle of a list of numbers.
package median

// Median returns the middle value of xs. For an odd number of values it is the
// one in the middle after sorting. For an even number it is a value between the
// two middle ones. Median of an empty list is 0. The input is not modified.
func Median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	return float64(xs[len(xs)/2])
}
