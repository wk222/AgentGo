package agent

import (
	"strings"
	"testing"
)

func TestBalancedModeHintsDescribeCodingVerificationLoop(t *testing.T) {
	hints := SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}.ModeHints()
	for _, want := range []string{
		"read the implementation and nearest tests before editing",
		"run the narrowest meaningful code_verify target",
		"treat failures as evidence to fix rather than guessing",
		"review file_changes or git diff",
	} {
		if !strings.Contains(hints, want) {
			t.Fatalf("balanced coding workflow hint missing %q in:\n%s", want, hints)
		}
	}
}
