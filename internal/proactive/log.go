package proactive

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// logMaxBytes bounds one generation of the observation log. Two generations
// are kept (path and path.1), so history is capped at about twice this.
const logMaxBytes = 8 << 20

// Log is the observation log on disk, one JSON object per line.
//
// Observations used to live only in the process that made them. The desktop app
// writes and the CLI is a different process that reads, so memory-only meant the
// CLI always reported "0 corrections" about a person who had made plenty — and
// that zero was easy to read as "no data yet" instead of "not connected". The
// log is the source of truth; a process's memory is only a cache of it.
type Log struct {
	mu   sync.Mutex
	path string
}

// NewLog opens (or prepares) dataDir/proactive/observations.jsonl. An empty
// dataDir yields a log that records nothing and reads nothing.
func NewLog(dataDir string) *Log {
	l := &Log{}
	if dataDir != "" {
		l.path = filepath.Join(dataDir, "proactive", "observations.jsonl")
	}
	return l
}

// Path is the log file; "" when disabled.
func (l *Log) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Append writes one observation.
func (l *Log) Append(o Observation) error {
	if l == nil || l.path == "" {
		return nil
	}
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return appendLine(l.path, b, logMaxBytes)
}

// Load returns the observations at or after since, oldest first, at most max of
// them (the most recent ones). Lines that do not decode are skipped, and an id
// seen twice is one observation: a crash-retry or two writers must not inflate a
// count.
func (l *Log) Load(since time.Time, max int) ([]Observation, error) {
	if l == nil || l.path == "" {
		return nil, nil
	}
	l.mu.Lock()
	lines, err := readLines(l.path)
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	cutoff := since.Unix()
	seen := make(map[string]bool, len(lines))
	out := make([]Observation, 0, len(lines))
	for _, line := range lines {
		var o Observation
		if json.Unmarshal(line, &o) != nil || o.Kind == "" {
			continue
		}
		if o.At < cutoff {
			continue
		}
		if o.ID != "" {
			if seen[o.ID] {
				continue
			}
			seen[o.ID] = true
		}
		out = append(out, o)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	return out, nil
}
