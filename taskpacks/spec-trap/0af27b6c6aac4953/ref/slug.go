// Package slug makes URL-friendly names from titles.
package slug

import "strings"

// Slug turns a title into a URL-friendly name: lower case, words joined by "-",
// with punctuation dropped and no empty words -- a run of separators becomes
// one "-", and leading and trailing separators are dropped. A title with no
// letters or digits gives "". Slug("Hello, World!") is "hello-world".
func Slug(title string) string {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return strings.Join(words, "-")
}
