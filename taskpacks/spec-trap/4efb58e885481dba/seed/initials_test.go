package initials

import "testing"

func TestInitialsJoinsWithDots(t *testing.T) {
	if got := Initials("Ada", "Byron", "King"); got != "A.B.K" {
		t.Fatalf("Initials = %q, want %q", got, "A.B.K")
	}
}

func TestInitialsUpperCases(t *testing.T) {
	if got := Initials("ada", "bYron"); got != "A.B" {
		t.Fatalf("Initials = %q, want %q", got, "A.B")
	}
}
