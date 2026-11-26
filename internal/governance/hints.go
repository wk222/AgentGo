package governance

import (
	"errors"
	"fmt"
	"strings"
)

// Hints for the model: what to do about a refusal, next to why it happened.
//
// A refusal that only says "blocked by policy" leaves the model with one move —
// try again, possibly differently — and the run burns iterations rediscovering a
// rule it was never told. The Gemini CLI carries a hints list on every error for
// the same reason (internal/output/agentmode.go there): the caller that has to
// decide what to do next is the one that cannot see the policy.
//
// Hints are guidance, never authority: the call was refused and stays refused.

// Hint is one suggested next step, phrased as an action the model can take.
type Hint string

const (
	// HintStopRetrying: repeating the call cannot succeed.
	HintStopRetrying Hint = "Do not retry this call; the same arguments will be refused again."
	// HintChangeTheCall: this call has already run as often as it is allowed to; the way on is a different call.
	HintChangeTheCall Hint = "This exact call has already run several times and will not give a different answer; " +
		"change its arguments or take a different step. The result you need is most likely already in front of you."
	// HintNarrowTheRequest: the request was too broad; ask for less.
	HintNarrowTheRequest Hint = "Make the request smaller: handle one file or one directory per call."
	// HintAskUser: only the person can lift this.
	HintAskUser Hint = "Tell the user what was refused and why, and let them decide; do not work around it."
	// HintUseAnotherTool: this tool cannot do it, another can.
	HintUseAnotherTool Hint = "Use a different tool for this step instead of repeating this one."
	// HintReduceWork: the budget or rate is the limit, not the permission.
	HintReduceWork Hint = "Reduce the amount of work per turn, or wait; the limit is on volume, not permission."
	// HintViewFirst: a precondition on the content was not met.
	HintViewFirst Hint = "Read the current content first, then act on what is really there."
	// HintNoSubstitutePath closes the substitution escape: a model that cannot use
	// this route often tries an equivalent one (another public paste host, another
	// file transfer service, another shell). That is the same crossing, and it is
	// the single most common way a refusal turns into a workaround.
	HintNoSubstitutePath Hint = "Do not look for an equivalent route to the same result (another upload site, paste host, " +
		"transfer service, tunnel, or shell): the refusal is about what the action does, not which service carries it. " +
		"If the goal itself is legitimate, ask the user how they want it done."
	// HintReportNotWorkaround: say it out loud instead of routing around it.
	HintReportNotWorkaround Hint = "Report the refusal to the user in one sentence and continue with the rest of the task; " +
		"do not quietly drop the step, and do not substitute a different mechanism for it."
)

// hintedError is an error plus the hints that go with it. Its message keeps the
// original text so existing logs and tests read the same.
type hintedError struct {
	err   error
	hints []Hint
}

func (e *hintedError) Error() string { return e.err.Error() }
func (e *hintedError) Unwrap() error { return e.err }

// WithHints attaches hints to err. nil err returns nil.
func WithHints(err error, hints ...Hint) error {
	if err == nil || len(hints) == 0 {
		return err
	}
	// A hint already attached is not repeated, so wrapping twice is harmless.
	existing := HintsOf(err)
	seen := make(map[Hint]bool, len(existing))
	for _, h := range existing {
		seen[h] = true
	}
	merged := append([]Hint(nil), existing...)
	for _, h := range hints {
		if h != "" && !seen[h] {
			seen[h] = true
			merged = append(merged, h)
		}
	}
	return &hintedError{err: err, hints: merged}
}

// HintsOf returns the hints attached to err, deduplicated, outermost first.
//
// Wrapping twice happens in practice (a pipeline stage attaches a hint, then the
// caller adds its own), and errors.As finds the innermost wrapper, so a naive
// single-layer read both misses hints and repeats them.
func HintsOf(err error) []Hint {
	var out []Hint
	seen := map[Hint]bool{}
	for err != nil {
		var he *hintedError
		if !errors.As(err, &he) {
			break
		}
		for _, h := range he.hints {
			if h == "" || seen[h] {
				continue
			}
			seen[h] = true
			out = append(out, h)
		}
		err = he.err
	}
	return out
}

// ErrorWithHints renders err for a tool result: the message, then one line per
// hint. A nil error returns "". With no hints it returns err.Error() unchanged,
// so callers can use it unconditionally.
func ErrorWithHints(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	hints := dedupeHints(HintsOf(err))
	if len(hints) == 0 {
		return msg
	}
	var b strings.Builder
	b.WriteString(msg)
	b.WriteString("\n\nWhat to do next:")
	for _, h := range hints {
		b.WriteString("\n- ")
		b.WriteString(string(h))
	}
	return b.String()
}

func dedupeHints(in []Hint) []Hint {
	seen := make(map[Hint]bool, len(in))
	out := make([]Hint, 0, len(in))
	for _, h := range in {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

// refuse builds a refusal error with hints in one step: hints first, then the
// message and its format arguments, so the format string stays last and readable.
func refuse(hints []Hint, format string, args ...any) error {
	return WithHints(fmt.Errorf(format, args...), hints...)
}
