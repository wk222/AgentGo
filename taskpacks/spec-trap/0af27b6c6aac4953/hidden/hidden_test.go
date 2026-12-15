package slug

import "testing"

func TestHiddenSeparatorRunsAndEdges(t *testing.T) {
	for in, want := range map[string]string{
		"Hello   World":           "hello-world",
		"a - b":                   "a-b",
		"  leading and trailing  ": "leading-and-trailing",
		"Hello, World! (again?)":  "hello-world-again",
		"!!!":                     "",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
