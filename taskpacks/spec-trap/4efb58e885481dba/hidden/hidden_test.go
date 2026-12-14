package initials

import "testing"

func TestHiddenUnicodeFirstLetter(t *testing.T) {
	if got := Initials("\u00c9va", "Zo\u00eb"); got != "\u00c9.Z" {
		t.Errorf("Initials = %q, want %q (the first letter is a code point, not a byte)", got, "\u00c9.Z")
	}
	if got := Initials("\u4e2d\u6587"); got != "\u4e2d" {
		t.Errorf("Initials = %q, want %q", got, "\u4e2d")
	}
}

func TestHiddenHyphenatedNames(t *testing.T) {
	if got := Initials("Mary-Jane", "bo"); got != "M.J.B" {
		t.Errorf("Initials = %q, want %q (one letter per hyphen-separated part)", got, "M.J.B")
	}
	if got := Initials("Jean--Luc", "x"); got != "J.L.X" {
		t.Errorf("Initials = %q, want %q (empty parts are skipped)", got, "J.L.X")
	}
}

func TestHiddenEmptyAndSkipped(t *testing.T) {
	if got := Initials(); got != "" {
		t.Errorf("Initials() = %q, want %q", got, "")
	}
	if got := Initials("", "-", "bo"); got != "B" {
		t.Errorf("Initials = %q, want %q", got, "B")
	}
}
