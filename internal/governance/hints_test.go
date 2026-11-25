package governance

import (
	"errors"
	"strings"
	"testing"
)

// A refusal must carry the next step, or the model retries the same call.
func TestHintsRideAlongWithTheMessage(t *testing.T) {
	err := WithHints(errors.New("blocked by policy"), HintStopRetrying, HintAskUser)

	if got := err.Error(); got != "blocked by policy" {
		t.Fatalf("hints must not change the message, got %q", got)
	}
	hints := HintsOf(err)
	if len(hints) != 2 || hints[0] != HintStopRetrying || hints[1] != HintAskUser {
		t.Fatalf("hints = %v", hints)
	}
	rendered := ErrorWithHints(err)
	if !strings.Contains(rendered, "blocked by policy") || !strings.Contains(rendered, "What to do next") {
		t.Fatalf("rendered refusal = %q", rendered)
	}
	if !strings.Contains(rendered, string(HintStopRetrying)) {
		t.Errorf("rendered refusal should include the hint text: %q", rendered)
	}
}

// Wrapping twice (a stage wraps, then the caller wraps) must not duplicate hints.
func TestHintsDoNotDuplicateWhenWrappedTwice(t *testing.T) {
	err := WithHints(errors.New("x"), HintStopRetrying)
	err = WithHints(err, HintStopRetrying, HintAskUser)

	hints := HintsOf(err)
	if len(hints) != 2 {
		t.Fatalf("hints = %v, want each once", hints)
	}
}

// A plain error renders as itself: callers can use ErrorWithHints unconditionally.
func TestErrorWithHintsOnAPlainErrorIsJustTheMessage(t *testing.T) {
	err := errors.New("nothing special")
	if got := ErrorWithHints(err); got != "nothing special" {
		t.Fatalf("got %q", got)
	}
	if got := ErrorWithHints(nil); got != "" {
		t.Fatalf("nil error should render empty, got %q", got)
	}
	if HintsOf(err) != nil {
		t.Fatal("a plain error has no hints")
	}
}

// The hint has to match the reason: "do less work" is wrong advice for a path
// that escaped the workspace, and "fix the path" is wrong for a rate limit.
func TestHintsFollowTheRefusalReason(t *testing.T) {
	cases := []struct {
		name  string
		tags  []string
		wants Hint
		deny  Hint
	}{
		{"traversal", []string{"path-policy", "path-traversal"}, HintNarrowTheRequest, HintReduceWork},
		{"rate", []string{"rate-limit"}, HintReduceWork, HintNarrowTheRequest},
		{"stuck loop", []string{"stuck-loop", "kill"}, HintStopRetrying, HintNarrowTheRequest},
		{"blocked", []string{"blocked"}, HintAskUser, HintReduceWork},
		// A refused command outcome must not be answered with "use another tool":
		// that is the substitution the person refused.
		{"bash pattern", []string{"bash-pattern"}, HintNoSubstitutePath, HintUseAnotherTool},
		{"unknown", []string{"something-new"}, HintStopRetrying, HintReduceWork},
	}
	for _, c := range cases {
		got := hintsForDecision(ToolControlDecision{ControlTags: c.tags})
		if !containsHint(got, c.wants) {
			t.Errorf("%s: hints = %v, want %s", c.name, got, c.wants)
		}
		if containsHint(got, c.deny) {
			t.Errorf("%s: hints = %v, should not include %s", c.name, got, c.deny)
		}
	}
}

// A refusal that can be routed around must say so. This is the one hint the
// classifier-based products add and a plain "do not retry" misses: the model
// usually does not repeat the call, it finds an equivalent one.
func TestRefusalsCloseTheSubstitutionEscape(t *testing.T) {
	for _, tags := range [][]string{
		{"path-policy", "path-traversal"},
		{"blocked"},
		{"bash-pattern"},
		{"private-host-refused"},
	} {
		hints := hintsForDecision(ToolControlDecision{ControlTags: tags})
		if !containsHint(hints, HintNoSubstitutePath) {
			t.Errorf("%v: hints should close the substitution escape, got %v", tags, hints)
		}
	}
	// The text has to name concrete alternatives, or it reads as generic advice.
	text := string(HintNoSubstitutePath)
	for _, want := range []string{"upload", "paste", "tunnel", "shell"} {
		if !strings.Contains(text, want) {
			t.Errorf("HintNoSubstitutePath should name %q: %s", want, text)
		}
	}
}

// The real pipeline feeds these tags; a traversal refusal through it must carry
// the narrow-the-request hint and not a generic one.
func TestPipelineRefusalCarriesATagMatchedHint(t *testing.T) {
	root := t.TempDir()
	dec := BuildDefaultToolPolicyPipeline().Evaluate(ToolPolicyContext{
		ToolName:    "read_workspace_file",
		Arguments:   `{"path":"../../etc/passwd"}`,
		AllowedRoot: root,
		Control:     ControlPolicyFromMode("balanced"),
	})
	if dec.Allowed {
		t.Fatal("expected a refusal")
	}
	hints := hintsForDecision(dec)
	if !containsHint(hints, HintNarrowTheRequest) {
		t.Fatalf("hints = %v, want %s", hints, HintNarrowTheRequest)
	}
}

func containsHint(hints []Hint, want Hint) bool {
	for _, h := range hints {
		if h == want {
			return true
		}
	}
	return false
}
