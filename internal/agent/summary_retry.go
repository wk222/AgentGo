package agent

import (
	"sync"
	"time"
)

// How soon a conversation summary is tried again after one has failed.
//
// It is kept per session and outside the summary middleware. The middleware is built again every time a run
// resumes (after an approval, for one), and a cooldown held inside it was forgotten at each resume. In the live
// runs of a coding task, where every command and edit was approved, that was a summary attempt at nearly every
// model call; a model that needed longer than the time limit never got one through. One run made 12 attempts and
// spent 263 s of its 696 s waiting for them.
//
// Each failure in a row waits longer than the one before, and the first summary that works starts over. While
// the summary is not tried, the spine's deterministic checkpoints keep the conversation within its budget.

var summaryRetryDelays = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// summaryAfterSuccess is the pause after a summary that did shorten the conversation.
const summaryAfterSuccess = 10 * time.Second

// summaryDefaultTimeout is the time a summary may take when the canvas does not say how long a model call may.
const summaryDefaultTimeout = 60 * time.Second

// summaryTimeout is the time one summary may take: what the canvas allows a model call. The summary is a model
// call over the whole conversation and a reply of up to 2 048 tokens; a fixed 20 s was shorter than that took
// for some models, which then failed every time.
func summaryTimeout(policy CanvasPolicy) time.Duration {
	if policy.LLMTimeout > 0 {
		return policy.LLMTimeout
	}
	return summaryDefaultTimeout
}

// summaryClock is the clock the pauses are measured on; tests move it.
var summaryClock = time.Now

type summaryRetry struct {
	failures int       // in a row
	next     time.Time // no attempt before this
	touched  time.Time
}

// summaryRetryStore holds the pauses of the sessions it is asked about. The zero value is ready to use.
type summaryRetryStore struct {
	mu sync.Mutex
	by map[string]*summaryRetry
}

// summaryRetries is the store of the process, keyed by session.
var summaryRetries = &summaryRetryStore{}

// entry returns the record for key. The caller holds the lock.
func (s *summaryRetryStore) entry(key string, now time.Time) *summaryRetry {
	if s.by == nil {
		s.by = map[string]*summaryRetry{}
	}
	r := s.by[key]
	if r == nil {
		if len(s.by) >= 256 {
			for k, old := range s.by {
				if now.Sub(old.touched) > 24*time.Hour {
					delete(s.by, k)
				}
			}
		}
		r = &summaryRetry{}
		s.by[key] = r
	}
	r.touched = now
	return r
}

// mayRun reports whether a summary may be tried for key now.
func (s *summaryRetryStore) mayRun(key string) bool {
	now := summaryClock()
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.by[key]
	return r == nil || !now.Before(r.next)
}

// failed records a failed attempt and returns how long it will be before the next one.
func (s *summaryRetryStore) failed(key string) time.Duration {
	now := summaryClock()
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.entry(key, now)
	r.failures++
	wait := summaryRetryDelays[min(r.failures, len(summaryRetryDelays))-1]
	r.next = now.Add(wait)
	return wait
}

// worked records a summary that shortened the conversation.
func (s *summaryRetryStore) worked(key string) {
	now := summaryClock()
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.entry(key, now)
	r.failures = 0
	r.next = now.Add(summaryAfterSuccess)
}
