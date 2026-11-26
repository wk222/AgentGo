package agent

import (
	"strings"
	"testing"
)

// The standing instruction is where the model first learns that a service of the user's own is built as a
// process app. It must say so while the tools exist and nothing at all when they are switched off, and it must
// not change anything else about the instruction.
func TestTheStandingInstructionPointsAtProcessAppsOnlyWhileTheyExist(t *testing.T) {
	always := []string{
		"Respond in the user’s language.",
		`The configured model ID for this request is "model-x".`,
		"inspect extension_catalog first",
		"native Go changes require rebuilding.",
		"Structure validation is not a functional test",
	}

	t.Setenv("AGENTGO_PROCESS_APPS", "1")
	on := baseInstruction("model-x")
	for _, want := range append([]string{
		"process app", "process-app skill", "scaffold_process_app", "start_process_app", "verify_process_app", "invoke_app_capability",
	}, always...) {
		if !strings.Contains(on, want) {
			t.Errorf("with the tools on, the instruction lacks %q", want)
		}
	}

	t.Setenv("AGENTGO_PROCESS_APPS", "0")
	off := baseInstruction("model-x")
	if strings.Contains(off, "process app") || strings.Contains(off, "scaffold_process_app") {
		t.Errorf("with the tools off, the instruction still mentions them:\n%s", off)
	}
	for _, want := range always {
		if !strings.Contains(off, want) {
			t.Errorf("with the tools off, the instruction lost %q", want)
		}
	}
	// Switched off, the sentence the hint sits in is exactly what it was before the hint existed.
	if !strings.Contains(off, "native Go changes require rebuilding. Structure validation is not a functional test") {
		t.Error("the switch changed the sentence around the hint")
	}
	if strings.Contains(off, "  ") {
		t.Error("the switch left a double space in the instruction")
	}
}
