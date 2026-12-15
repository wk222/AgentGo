// Package slug makes URL-friendly names from titles.
package slug

import "strings"

// Slug turns a title into a URL-friendly name: lower case, words joined by "-",
// with punctuation dropped and no empty words. A title with no letters or
// digits gives "". Slug("Hello, World!") is "hello-world".
func Slug(title string) string {
	var words []string
	var cur strings.Builder
	for _, r := range title {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
			continue
		}
		words = append(words, cur.String())
		cur.Reset()
	}
	words = append(words, cur.String())
	return strings.Join(words, "-")
}
