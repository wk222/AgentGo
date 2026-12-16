package fastmodel

import (
	"sort"
	"sync"
	"time"
)

// Record is one fast-model call and how it ended.
type Record struct {
	// Label names the task that made the call, so a slow consumer can be told
	// apart from a slow channel.
	Label        string
	Model        string
	Streamed     bool
	Status       string
	FirstTokenMS int64
	TotalMS      int64
	OutChars     int
	At           time.Time
}

// Stats is the aggregate view of the recorded calls.
type Stats struct {
	Requests      int            `json:"requests"`
	OK            int            `json:"ok"`
	Timeouts      int            `json:"timeouts"`
	Cancelled     int            `json:"cancelled"`
	Errors        int            `json:"errors"`
	FirstTokenP50 int64          `json:"first_token_p50_ms"`
	FirstTokenP95 int64          `json:"first_token_p95_ms"`
	TotalP50      int64          `json:"total_p50_ms"`
	TotalP95      int64          `json:"total_p95_ms"`
	Model         string         `json:"model"`
	Dedicated     bool           `json:"dedicated"`
	ByLabel       map[string]int `json:"by_label"`
}

// Metrics keeps the most recent calls in memory. A session can make thousands
// of them, so this is a ring, not a table: it answers "is this channel getting
// slower" without growing without bound.
type Metrics struct {
	mu  sync.Mutex
	max int
	buf []Record
}

// NewMetrics returns a ring holding the last max records.
func NewMetrics(max int) *Metrics {
	if max <= 0 {
		max = 500
	}
	return &Metrics{max: max}
}

// Add records one finished call, evicting the oldest when the ring is full.
func (m *Metrics) Add(r Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.buf) >= m.max {
		m.buf = m.buf[1:]
	}
	m.buf = append(m.buf, r)
}

// Records returns a copy of the ring, oldest first.
func (m *Metrics) Records() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Record, len(m.buf))
	copy(out, m.buf)
	return out
}

// Snapshot aggregates the ring. Latency percentiles cover successful calls
// only: a cancelled or failed one says nothing about how fast the model is.
func (m *Metrics) Snapshot() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()

	s := Stats{ByLabel: map[string]int{}}
	var first, total []int64
	for _, r := range m.buf {
		s.Requests++
		if r.Label != "" {
			s.ByLabel[r.Label]++
		}
		switch r.Status {
		case StatusOK:
			s.OK++
			first = append(first, r.FirstTokenMS)
			total = append(total, r.TotalMS)
		case StatusTimeout:
			s.Timeouts++
		case StatusCancelled:
			s.Cancelled++
		default:
			s.Errors++
		}
	}
	s.FirstTokenP50, s.FirstTokenP95 = percentiles(first)
	s.TotalP50, s.TotalP95 = percentiles(total)
	return s
}

// percentiles returns the nearest-rank p50 and p95 of vals; 0 for an empty set.
func percentiles(vals []int64) (int64, int64) {
	if len(vals) == 0 {
		return 0, 0
	}
	sorted := append([]int64(nil), vals...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[rank(len(sorted), 0.50)], sorted[rank(len(sorted), 0.95)]
}

// rank is the nearest-rank index for a quantile over n values.
func rank(n int, q float64) int {
	i := int(float64(n)*q+0.5) - 1
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}
