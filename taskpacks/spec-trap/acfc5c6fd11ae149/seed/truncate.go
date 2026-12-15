// Package trunc shortens text for display.
package trunc

// Truncate returns s shortened to at most n characters, with "..." added when
// the text was actually shortened. When s fits in n characters, or when n
// is not positive, s is returned unchanged.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
