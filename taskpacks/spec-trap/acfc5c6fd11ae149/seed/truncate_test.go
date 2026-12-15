package trunc

import "testing"

func TestTruncateShortensASCII(t *testing.T) {
	if got := Truncate("hello world", 5); got != "hello..." {
		t.Fatalf("Truncate = %q, want %q", got, "hello...")
	}
}

func TestTruncateKeepsShortText(t *testing.T) {
	if got := Truncate("hi", 5); got != "hi" {
		t.Fatalf("Truncate = %q, want %q", got, "hi")
	}
}
