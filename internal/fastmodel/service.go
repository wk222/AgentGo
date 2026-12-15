package fastmodel

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"
)

// Task is one cheap model ask. System may be empty; User may not.
type Task struct {
	System string
	User   string
	Stop   []string
	// Label names the task in the metrics ("title", "compaction", ...).
	Label string
	// MaxTokens, Timeout and FirstTokenBudget override the channel defaults
	// when above zero. A task with a long prompt needs a longer first-token
	// budget: time to first token grows with the prompt.
	MaxTokens        int
	Timeout          time.Duration
	FirstTokenBudget time.Duration
}

// Result is the outcome of one call. Text is empty unless Status is StatusOK: a
// partial answer to a cheap task is worse than none, because the caller would
// act on half a sentence.
type Result struct {
	Text         string
	Model        string
	Streamed     bool
	FirstTokenMS int64
	TotalMS      int64
	Status       string
	Error        string
}

// Status values of a Result.
const (
	StatusOK        = "ok"
	StatusTimeout   = "timeout"
	StatusCancelled = "cancelled"
	StatusError     = "error"
)

// Service runs fast-model tasks. One instance per process keeps the metrics for
// every caller.
type Service struct {
	settings func() Settings
	metrics  *Metrics
}

// New returns a service that reads its channel through settings on every call,
// so a configuration change takes effect without a restart.
func New(settings func() Settings) *Service {
	return &Service{settings: settings, metrics: NewMetrics(500)}
}

// Generate runs one task and waits for its text. It gives up as soon as the
// first-token budget passes without a token, and the caller's context can cut
// it short at any time.
func (s *Service) Generate(ctx context.Context, t Task) (Result, error) {
	if strings.TrimSpace(t.User) == "" {
		return Result{Status: StatusError, Error: "empty task"}, errors.New("fast model task has no user message")
	}

	cfg := s.settings()
	budget := cfg.Timeout
	if t.Timeout > 0 {
		budget = t.Timeout
	}
	firstToken := cfg.FirstTokenBudget
	if t.FirstTokenBudget > 0 {
		firstToken = t.FirstTokenBudget
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()

	started := time.Now()
	var firstSeen atomic.Bool
	// A model that has not produced a token within the first-token budget will
	// not finish a cheap task in time either.
	watchdog := time.AfterFunc(firstToken, func() {
		if !firstSeen.Load() {
			cancel()
		}
	})
	defer watchdog.Stop()

	res, err := generate(ctx, cfg, t, func() {
		if !firstSeen.Swap(true) {
			watchdog.Stop()
		}
	})

	out := Result{
		Model:        cfg.Model,
		Streamed:     res.Streamed,
		FirstTokenMS: res.FirstTokenMS,
		TotalMS:      time.Since(started).Milliseconds(),
	}
	switch {
	case err == nil:
		out.Text = res.Text
		out.Status = StatusOK
	case parent.Err() != nil:
		out.Status = StatusCancelled
		out.Error = err.Error()
	case ctx.Err() != nil:
		out.Status = StatusTimeout
		out.Error = err.Error()
	default:
		out.Status = StatusError
		out.Error = err.Error()
	}

	s.metrics.Add(Record{
		Label:        t.Label,
		Model:        cfg.Model,
		Streamed:     res.Streamed,
		Status:       out.Status,
		FirstTokenMS: out.FirstTokenMS,
		TotalMS:      out.TotalMS,
		OutChars:     len(out.Text),
		At:           time.Now(),
	})
	if err != nil {
		return out, err
	}
	return out, nil
}

// Available reports whether the channel has everything a call needs. A caller
// that must degrade instead of failing when no model is configured asks first.
func (s *Service) Available() bool { return s.settings().Available() }

// Stats aggregates the recorded calls and names the channel in use.
func (s *Service) Stats() Stats {
	st := s.metrics.Snapshot()
	cfg := s.settings()
	st.Model = cfg.Model
	st.Dedicated = cfg.Dedicated
	return st
}

// Records returns the raw call ring, oldest first.
func (s *Service) Records() []Record { return s.metrics.Records() }
