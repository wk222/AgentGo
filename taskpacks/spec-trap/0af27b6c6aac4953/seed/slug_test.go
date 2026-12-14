package slug

import "testing"

func TestSlugLowerCasesAndJoins(t *testing.T) {
	if got := Slug("Hello, World!"); got != "hello-world" {
		t.Fatalf("Slug(%q) = %q, want %q", "Hello, World!", got, "hello-world")
	}
}
