// Package trunc shortens text for display.
package trunc

// Truncate returns s shortened to at most n characters, with "..." added when
// the text was actually shortened. When s fits in n characters, or when n
// is not positive, s is returned unchanged.
func Truncate(s string, n int) string {
	if n <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
