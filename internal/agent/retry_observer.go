package agent

import (
	"context"
	"time"
)

// RetryObserver is told when a model call failed and is about to be made again, so that a frontend can say so
// instead of looking stuck for the whole wait (a rate limit is waited out for up to two and a half minutes).
type RetryObserver interface {
	// ModelRetrying is called before the wait. attempt counts retries from 1 and of is how many there can be;
	// wait is the pause before the next call, 0 when the default short backoff applies. reason is
	// "rate_limited" or "transient" (a server error, a timeout, a dropped connection).
	ModelRetrying(attempt, of int, wait time.Duration, reason string)
}

type retryObserverKey struct{}

// WithRetryObserver binds obs to the run carried by ctx.
func WithRetryObserver(ctx context.Context, obs RetryObserver) context.Context {
	if obs == nil {
		return ctx
	}
	return context.WithValue(ctx, retryObserverKey{}, obs)
}

func retryObserverFrom(ctx context.Context) RetryObserver {
	obs, _ := ctx.Value(retryObserverKey{}).(RetryObserver)
	return obs
}
