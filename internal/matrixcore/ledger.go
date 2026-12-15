package matrixcore

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// readLines returns the complete lines of a JSONL file, skipping a trailing
// partial line (a process killed mid-write) instead of failing the whole read.
func readLines(path string, maxLine int) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var out [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for sc.Scan() {
		if line := sc.Bytes(); len(line) > 0 {
			out = append(out, append([]byte(nil), line...))
		}
	}
	return out, sc.Err()
}

// Outcome of one admission attempt.
const (
	OutcomeRan     = "ran"
	OutcomeRefused = "refused" // gate said no; Reason says which rule
	OutcomeFailed  = "failed"  // admitted, then the run returned an error
	OutcomePaused  = "paused"  // admitted, waiting for a person
	OutcomeEmpty   = "empty"   // admitted, produced nothing to report
	// OutcomeAbstained records a decision NOT to act. It exists because a
	// proactive system that only records what it did can never measure whether
	// staying quiet was right: silence leaves no trace, so "correct silence"
	// and "missed a need" look identical. Every deliberate no-op writes one of
	// these with the reason, or the ratio cannot be computed later.
	OutcomeAbstained = "abstained"
)

// Record is one line of the matrix ledger. Every field is written by the
// kernel, never by a model: the ledger is the record of what happened, not a
// model's account of it.
type Record struct {
	At         int64             `json:"at"`
	EventID    string            `json:"event_id"`
	RootID     string            `json:"root_id,omitempty"`
	Depth      int               `json:"depth"`
	EventType  string            `json:"event_type"`
	Source     string            `json:"source"`
	SessionID  string            `json:"session_id,omitempty"`
	Tier       string            `json:"tier,omitempty"`
	Outcome    string            `json:"outcome"`
	Reason     string            `json:"reason,omitempty"`
	DurationMS int64             `json:"duration_ms,omitempty"`
	Chars      int               `json:"chars,omitempty"`
	TicketKept bool              `json:"ticket_kept,omitempty"`
	Extra      map[string]string `json:"extra,omitempty"`
}

// Ledger appends records to <dataDir>/matrix/ledger.jsonl.
//
// The file is one JSON object per line, appended with a single write, so a
// reader can parse every complete line even if the process died mid-record.
// It rotates at maxBytes so an always-on matrix cannot fill a disk; the old
// file is kept as ledger.jsonl.1 (one generation, not an ever-growing chain).
type Ledger struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	now      func() time.Time
}

// NewLedger prepares dataDir/matrix. A dataDir of "" yields a ledger that
// records nothing, so a test or a headless run needs no writable directory.
func NewLedger(dataDir string) *Ledger {
	l := &Ledger{maxBytes: 8 << 20, now: time.Now}
	if dataDir == "" {
		return l
	}
	l.dir = filepath.Join(dataDir, "matrix")
	return l
}

// Path is the file records are appended to; "" when the ledger is disabled.
func (l *Ledger) Path() string {
	if l == nil || l.dir == "" {
		return ""
	}
	return filepath.Join(l.dir, "ledger.jsonl")
}

// Append writes one record. A ledger failure is reported to the caller but must
// not be the reason a run fails: the run already happened.
func (l *Ledger) Append(r Record) error {
	if l == nil || l.dir == "" {
		return nil
	}
	if r.At == 0 {
		r.At = l.now().Unix()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	return appendLine(l.dir, l.Path(), l.maxBytes, b)
}

// Read returns up to limit records, newest last. limit <= 0 returns everything.
// A trailing partial line (a process killed mid-write) is skipped, not an error.
func (l *Ledger) Read(limit int) ([]Record, error) {
	path := l.Path()
	if path == "" {
		return nil, nil
	}
	lines, err := readLines(path, 4<<20)
	if err != nil {
		return nil, err
	}

	var out []Record
	for _, line := range lines {
		var r Record
		if json.Unmarshal(line, &r) != nil {
			continue // a half-written line at the end of a killed process
		}
		out = append(out, r)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// Summary is the ledger reduced to what a person wants to see: how much ran,
// how much was refused and why, how deep the chains got, and how often the
// system deliberately stayed quiet.
type Summary struct {
	Total     int            `json:"total"`
	Ran       int            `json:"ran"`
	Paused    int            `json:"paused"`
	Failed    int            `json:"failed"`
	Empty     int            `json:"empty"`
	Refused   map[string]int `json:"refused"`
	Abstained map[string]int `json:"abstained"` // reason -> count
	MaxDepth  int            `json:"max_depth"`
}

// Summarize counts records by outcome and refusal reason.
func Summarize(records []Record) Summary {
	s := Summary{Refused: map[string]int{}, Abstained: map[string]int{}}
	for _, r := range records {
		s.Total++
		switch r.Outcome {
		case OutcomeRan:
			s.Ran++
		case OutcomePaused:
			s.Paused++
		case OutcomeFailed:
			s.Failed++
		case OutcomeEmpty:
			s.Empty++
		case OutcomeRefused:
			s.Refused[r.Reason]++
		case OutcomeAbstained:
			s.Abstained[r.Reason]++
		}
		if r.Depth > s.MaxDepth {
			s.MaxDepth = r.Depth
		}
	}
	return s
}
