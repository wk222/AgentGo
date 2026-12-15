package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cloudwego/eino/compose"
)

// Node-level retry with backoff, borrowed from tRPC-Agent-Go's Graph where every
// node carries a retry policy. A node opts in through its config:
//
//	max_attempts          total attempts; 1 means no retry and is the default
//	retry_backoff_ms      delay before the second attempt; doubles per attempt
//	retry_max_backoff_ms  cap for that delay (0 = uncapped)
//
// Retrying is off unless a node asks for it, so no existing workflow changes
// behaviour. It is deliberately blind: a node whose first attempt already had a
// side effect (a tool call, a lease, a coding agent) will do it again, so opt in
// only where repeating is safe.
//
// A pause is never retried: a node that interrupts (ask_user, wait_signal, an
// approval) must stay paused, not run again. A cancelled or expired run stops
// too, and so does a node that already used up its attempts.
const (
	maxNodeAttempts = 10
	maxRetryDelay   = time.Hour
)

type nodeRetryPolicy struct {
	attempts   int
	backoff    time.Duration
	maxBackoff time.Duration
}

func retryPolicyFor(n Node) nodeRetryPolicy {
	p := nodeRetryPolicy{attempts: 1}
	if n.Config == nil {
		return p
	}
	// Agent-authored workflows must not be able to spin a node forever.
	p.attempts = intFromConfig(n.Config, "max_attempts", 1)
	if p.attempts < 1 {
		p.attempts = 1
	}
	if p.attempts > maxNodeAttempts {
		p.attempts = maxNodeAttempts
	}
	if ms := intFromConfig(n.Config, "retry_backoff_ms", 0); ms > 0 {
		p.backoff = time.Duration(ms) * time.Millisecond
	}
	if ms := intFromConfig(n.Config, "retry_max_backoff_ms", 0); ms > 0 {
		p.maxBackoff = time.Duration(ms) * time.Millisecond
	}
	return p
}

// delayBefore returns how long to wait before the attempt after `attempt`
// (1-based), doubling each time and never exceeding the cap.
func (p nodeRetryPolicy) delayBefore(attempt int) time.Duration {
	if p.backoff <= 0 {
		return 0
	}
	d := p.backoff
	for i := 1; i < attempt; i++ {
		if d >= maxRetryDelay/2 {
			d = maxRetryDelay
			break
		}
		d *= 2
	}
	if d > maxRetryDelay {
		d = maxRetryDelay
	}
	if p.maxBackoff > 0 && d > p.maxBackoff {
		d = p.maxBackoff
	}
	return d
}

// runNodeWithRetry runs one node and retries it while its policy allows. A
// failed attempt reports itself as a "node_retry" event; only the last failure
// becomes a "node_error", so a node that recovers does not look failed to the
// host (which routes node_error to proactive signals and attention).
func runNodeWithRetry(ctx context.Context, exec NodeExecutor, n Node, input, last string, rc *RunContext, stepID, stepInput string) (string, error) {
	policy := retryPolicyFor(n)
	for attempt := 1; ; attempt++ {
		out, err := exec.Execute(ctx, n, input, last, *rc)
		if err == nil {
			return out, nil
		}
		if attempt >= policy.attempts || !retryableNodeError(ctx, err) {
			return "", err
		}
		delay := policy.delayBefore(attempt)
		if rc != nil && rc.OnEvent != nil {
			// NodeType stays empty on purpose: consumers key on it (the host turns a
			// "notify" node type into a desktop notification), and a retry must not
			// look like one.
			rc.OnEvent(Event{
				ID:        stepID,
				RunID:     rc.RunID,
				NodeID:    n.ID,
				Type:      "node_retry",
				Input:     stepInput,
				Error:     err.Error(),
				Output:    fmt.Sprintf("attempt %d of %d failed, retrying in %s", attempt, policy.attempts, delay),
				Timestamp: time.Now().Unix(),
			})
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", err
			case <-timer.C:
			}
		}
	}
}

// retryableNodeError reports whether another attempt makes sense.
func retryableNodeError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return !isNodePause(err)
}

// isNodePause reports whether err is a node pausing the graph rather than
// failing it. A node's own pause is a *core.InterruptSignal; one that already
// went through the engine is an interrupt error.
func isNodePause(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := compose.IsInterruptRerunError(err); ok {
		return true
	}
	_, ok := compose.ExtractInterruptInfo(err)
	return ok
}
