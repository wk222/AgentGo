package matrixcore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Candidate is a task the system *considered* but has not necessarily carried
// out. It is the raw material of every proactive metric: without a record of
// what was proposed, when, on what evidence, and what the person did next, the
// only thing measurable is "how often did we talk", which is exactly the metric
// a system that can tune its own delivery will optimise toward.
//
// The four fields that matter later are not the text: they are Verdict (what
// the person did), Counterfactual (would they have done it anyway), and the two
// probabilities kept apart on purpose — Can is measurable with a verifier,
// Want only by feedback, and collapsing them loses the case "I could do this
// but you don't want it".
type Candidate struct {
	ID        string `json:"id"`
	At        int64  `json:"at"`
	SessionID string `json:"session_id,omitempty"`
	// Kind is the stage of the ladder this candidate was offered at:
	// record | digest | inbox | notify | draft | approved_run | autonomous.
	Kind string `json:"kind"`
	// Task is the proposed action in one line; empty means abstained.
	Task string `json:"task,omitempty"`
	// Evidence is where the inference came from: session turns, events, file
	// paths. A candidate with no evidence is the one failure mode that turns
	// this into guesswork, so an empty list is recorded, not hidden.
	Evidence []string `json:"evidence,omitempty"`

	// Can and Want are kept apart. Can is the probability the system could
	// actually do it (calibratable against a verifier); Want is the probability
	// the person wants it (only feedback can calibrate).
	Can  float64 `json:"can"`
	Want float64 `json:"want"`

	// Cost is what acting would have cost the person, used by the utility rule.
	Cost CandidateCost `json:"cost,omitempty"`

	// Verdict is what the person did: accepted | rejected | ignored | none.
	// "ignored" is a real answer (the proposal was seen and left alone), not a
	// missing value.
	Verdict string `json:"verdict"`
	// Counterfactual says whether the person would have done this without the
	// proposal: true | false | unknown. Only replay can fill it in, and only
	// sometimes; "unknown" must stay a value rather than be forced to false.
	Counterfactual string `json:"counterfactual"`
	// Outcome classifies the candidate once the counterfactual is known.
	Outcome string `json:"outcome,omitempty"`
	// AbstainReason is set when the kernel decided not to act.
	AbstainReason string `json:"abstain_reason,omitempty"`
}

// CandidateCost is what an interruption would have cost.
type CandidateCost struct {
	Interrupt  int    `json:"interrupt,omitempty"` // 1 (invisible) .. 5 (stops work)
	ReviewSecs int    `json:"review_secs,omitempty"`
	Risk       string `json:"risk,omitempty"` // low | mid | high
}

// Verdicts a person can give a proposal.
const (
	VerdictAccepted = "accepted"
	VerdictRejected = "rejected"
	VerdictIgnored  = "ignored"
	VerdictNone     = "none"
)

// Counterfactual labels.
const (
	CounterfactualYes     = "yes"     // they did it anyway: we only saved time
	CounterfactualNo      = "no"      // they did it only after the proposal
	CounterfactualUnknown = "unknown" // replay could not tell
)

// Outcome classes. These split the usual four-way confusion matrix where
// "said something and the user acted" merged two opposite things: help that
// saved time, and a suggestion that created the task it then answered.
const (
	ClassAccelerated    = "accelerated"     // acted, and would have anyway
	ClassInduced        = "induced"         // acted, but only because asked
	ClassWasted         = "wasted"          // proposal ignored or refused
	ClassCorrectSilence = "correct_silence" // stayed quiet, nothing was needed
	ClassMissed         = "missed"          // stayed quiet, they did it later anyway
	ClassMissedNeeded   = "missed_needed"   // stayed quiet, they then struggled
)

// Classify turns a candidate's verdict and counterfactual into one class. It
// is deliberately a pure function with an exhaustive switch: the classes are
// the measurement, so they must not be computed differently in two places.
func Classify(verdict, counterfactual string) string {
	switch verdict {
	case VerdictAccepted:
		switch counterfactual {
		case CounterfactualYes:
			return ClassAccelerated
		case CounterfactualNo:
			return ClassInduced
		}
		return "" // accepted but the counterfactual is not known yet: no class
	case VerdictRejected, VerdictIgnored:
		return ClassWasted
	case VerdictNone:
		switch counterfactual {
		case CounterfactualYes:
			return ClassMissed
		case CounterfactualNo:
			return ClassCorrectSilence
		}
	}
	return ""
}

// CandidateLedger appends candidates to <dataDir>/matrix/candidates.jsonl.
// It is separate from the admission ledger on purpose: this file grows with
// every consideration (which is far more frequent than every run), is read by
// replay tooling rather than by the gate, and may be pruned independently.
type CandidateLedger struct {
	dir      string
	maxBytes int64
	now      func() time.Time
}

// NewCandidateLedger prepares dataDir/matrix. A "" dir records nothing.
func NewCandidateLedger(dataDir string) *CandidateLedger {
	l := &CandidateLedger{maxBytes: 32 << 20, now: time.Now}
	if dataDir == "" {
		return l
	}
	l.dir = filepath.Join(dataDir, "matrix")
	return l
}

// Path is the candidates file; "" when disabled.
func (l *CandidateLedger) Path() string {
	if l == nil || l.dir == "" {
		return ""
	}
	return filepath.Join(l.dir, "candidates.jsonl")
}

// Append writes one candidate.
func (l *CandidateLedger) Append(c Candidate) error {
	if l == nil || l.dir == "" {
		return nil
	}
	if c.At == 0 {
		c.At = l.now().Unix()
	}
	if c.Verdict == "" {
		c.Verdict = VerdictNone
	}
	if c.Counterfactual == "" {
		c.Counterfactual = CounterfactualUnknown
	}
	if c.Outcome == "" {
		c.Outcome = Classify(c.Verdict, c.Counterfactual)
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return appendLine(l.dir, l.Path(), l.maxBytes, append(b, '\n'))
}

// Read returns up to limit candidates, newest last.
func (l *CandidateLedger) Read(limit int) ([]Candidate, error) {
	path := l.Path()
	if path == "" {
		return nil, nil
	}
	lines, err := readLines(path, 4<<20)
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(lines))
	for _, line := range lines {
		var c Candidate
		if json.Unmarshal(line, &c) != nil {
			continue
		}
		out = append(out, c)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// CandidateSummary is the ledger reduced to the confusion matrix that matters.
type CandidateSummary struct {
	Total        int            `json:"total"`
	ByKind       map[string]int `json:"by_kind"`
	ByClass      map[string]int `json:"by_class"`
	ByVerdict    map[string]int `json:"by_verdict"`
	Unclassified int            `json:"unclassified"`
}

// SummarizeCandidates counts candidates by kind, verdict and class. The
// counterfactual column is often unknown at first; those land in
// Unclassified, which is an honest number to show rather than a zero.
func SummarizeCandidates(cs []Candidate) CandidateSummary {
	s := CandidateSummary{
		ByKind:    map[string]int{},
		ByClass:   map[string]int{},
		ByVerdict: map[string]int{},
	}
	for _, c := range cs {
		s.Total++
		s.ByKind[nonEmpty(c.Kind, "record")]++
		s.ByVerdict[nonEmpty(c.Verdict, VerdictNone)]++
		if c.Outcome == "" {
			s.Unclassified++
			continue
		}
		s.ByClass[c.Outcome]++
	}
	return s
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// appendLine appends one already-encoded line, rotating at maxBytes. Shared by
// both ledgers so their rotation behaviour cannot drift apart.
func appendLine(dir, path string, maxBytes int64, line []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil && maxBytes > 0 && fi.Size()+int64(len(line)) > maxBytes {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, werr := f.Write(line); werr != nil {
		_ = f.Close()
		return werr
	}
	return f.Close()
}
