// Package initials builds monograms from names.
package initials

import "strings"

// Initials returns the first character of every given name, upper-cased and
// joined with "." -- Initials("Ada", "Byron") is "A.B". A hyphenated name
// contributes one letter per part. Empty names, and empty parts of
// hyphenated names, contribute nothing. When nothing is left the result is "".
func Initials(names ...string) string {
	var parts []string
	for _, n := range names {
		for _, p := range strings.Split(n, "-") {
			if p == "" {
				continue
			}
			parts = append(parts, strings.ToUpper(string([]rune(p)[0])))
		}
	}
	return strings.Join(parts, ".")
}
