package coderuntime

import (
	"context"
	"sync"
)

// SummarySlot carries a tool call's one-line summary from where the tool ran to where the call is reported.
//
// The agent loop's tool interface returns only a string, so a summary cannot ride on the return value. The
// reporting side (the tool-event middleware) puts a slot in the call's context before the call; the adapter
// that ran the tool writes the tool's Summary into it afterwards; the reporting side reads it. Each call has
// its own slot, so calls running in parallel cannot swap summaries.
type SummarySlot struct {
	mu   sync.Mutex
	text string
}

type summarySlotKey struct{}

// WithSummarySlot returns a context holding a fresh slot, and the slot.
func WithSummarySlot(ctx context.Context) (context.Context, *SummarySlot) {
	s := &SummarySlot{}
	return context.WithValue(ctx, summarySlotKey{}, s), s
}

// ReportSummary records the summary of the call ctx belongs to. It does nothing when the context has no slot,
// or when text is empty, so a caller outside the middleware (a test, a script) is not affected.
func ReportSummary(ctx context.Context, text string) {
	if text == "" {
		return
	}
	if s, ok := ctx.Value(summarySlotKey{}).(*SummarySlot); ok {
		s.mu.Lock()
		s.text = text
		s.mu.Unlock()
	}
}

// Text is the summary the call reported, or "" when it reported none.
func (s *SummarySlot) Text() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text
}
