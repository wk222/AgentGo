package agent

import (
	"context"
	"errors"
	"log"
	"math/rand"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// rateLimitErrorMarks are lowercase fragments of a "slow down" answer. These get a long wait: a limit counted per
// minute does not lift in the fraction of a second the default backoff allows.
var rateLimitErrorMarks = []string{
	"429", "too many requests", "rate limit", "qpm limit",
	"请求频率过高",
}

// quotaErrorMarks are lowercase fragments of an answer that says the account has run out of budget or credit. Some
// gateways send these with status 429 too, but no wait lifts them: retrying for two and a half minutes only delays
// the one message the person needs ("the budget is used up"). They are checked before the rate-limit marks.
var quotaErrorMarks = []string{
	"预算已超限", "预算已用完", "余额不足", "额度已用完", "额度不足",
	"insufficient_quota", "exceeded your current quota", "budget exceeded", "billing_hard_limit",
}

// transientErrorMarks are lowercase fragments of errors that a second attempt
// usually fixes: gateway and server failures, and connections or HTTP/2
// streams the peer dropped.
var transientErrorMarks = []string{
	"timeout",
	"502", "503", "504", "bad gateway", "service unavailable", "gateway time-out",
	"status code: 500", "internal server error", "status code: 529", "overloaded",
	"模型服务异常",
	"connection reset", "connection closed", "broken pipe", "unexpected eof",
	"goaway", "internal_error", "stream error",
}

type retryClass int

const (
	notRetryable retryClass = iota
	retryTransient
	retryRateLimited
)

// rateLimitWaits is how long to wait before each retry of a rate-limited call (the n-th retry waits the n-th
// entry): two minutes and a half in all, a little over the minute a per-minute limit takes to lift. It is a
// variable so that a test can shorten it.
var rateLimitWaits = []time.Duration{
	2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second,
	30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second,
}

// transientRetries is how many times any other transient failure is retried. Each attempt at a timeout can cost a
// whole timeout, so this stays at five however long a rate limit is waited out.
const transientRetries = 5

func classifyAPIError(err error) retryClass {
	if err == nil {
		return notRetryable
	}
	msg := strings.ToLower(err.Error())
	for _, mark := range quotaErrorMarks {
		if strings.Contains(msg, mark) {
			return notRetryable
		}
	}
	for _, mark := range rateLimitErrorMarks {
		if strings.Contains(msg, mark) {
			return retryRateLimited
		}
	}
	for _, mark := range transientErrorMarks {
		if strings.Contains(msg, mark) {
			return retryTransient
		}
	}
	return notRetryable
}

func isRetryableAPIError(err error) bool {
	return classifyAPIError(err) != notRetryable
}

// rateLimitBackoff is the wait before the attempt-th retry (1-based) of a rate-limited call, with up to a quarter
// more at random so that runs limited together do not come back together.
func rateLimitBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > len(rateLimitWaits) {
		attempt = len(rateLimitWaits)
	}
	wait := rateLimitWaits[attempt-1]
	if jitter := int64(wait / 4); jitter > 0 {
		wait += time.Duration(rand.Int63n(jitter))
	}
	return wait
}

// leakedToolMarkup is the fullwidth-bar tag DeepSeek models use for their own
// tool-call syntax. When a relay's parser fails to turn a call into structured
// tool_calls, the tail of that syntax arrives as ordinary reply text.
const leakedToolMarkup = "\uFF5CDSML\uFF5C"

// hasLeakedToolMarkup reports a reply whose tool call never became a tool call:
// no structured calls, but DeepSeek's call syntax sits in the text. The turn
// would end with garbage and no action, so it is better re-asked.
func hasLeakedToolMarkup(m *schema.Message) bool {
	return m != nil && len(m.ToolCalls) == 0 && strings.Contains(m.Content, leakedToolMarkup)
}

// willRetry reports the marker the ADK retry wrapper puts on a failed model
// attempt it is about to repeat. Consumers must skip it, not fail on it.
func willRetry(err error) bool {
	var marker *adk.WillRetryError
	return errors.As(err, &marker)
}

// shouldRetryModelCall decides whether one model attempt is retried: transient
// transport errors, and replies that carry leaked tool-call syntax. A rate limit
// is waited out for longer and retried more often than any other failure.
func shouldRetryModelCall(ctx context.Context, rc *adk.RetryContext) *adk.RetryDecision {
	switch {
	case rc.Err != nil:
		switch classifyAPIError(rc.Err) {
		case retryRateLimited:
			wait := rateLimitBackoff(rc.RetryAttempt)
			log.Printf("[model] rate limited, retry %d in %s: %v", rc.RetryAttempt, wait.Round(time.Millisecond), rc.Err)
			if obs := retryObserverFrom(ctx); obs != nil {
				obs.ModelRetrying(rc.RetryAttempt, len(rateLimitWaits), wait, "rate_limited")
			}
			return &adk.RetryDecision{Retry: true, Backoff: wait, RejectReason: "rate_limited"}
		case retryTransient:
			if rc.RetryAttempt > transientRetries {
				return &adk.RetryDecision{Retry: false, RejectReason: "transient_error"}
			}
			log.Printf("[model] transient failure, retry %d: %v", rc.RetryAttempt, rc.Err)
			if obs := retryObserverFrom(ctx); obs != nil {
				obs.ModelRetrying(rc.RetryAttempt, transientRetries, 0, "transient")
			}
			return &adk.RetryDecision{Retry: true, RejectReason: "transient_error"}
		}
		return &adk.RetryDecision{Retry: false, RejectReason: "transient_error"}
	case hasLeakedToolMarkup(rc.OutputMessage):
		return &adk.RetryDecision{Retry: true, RejectReason: "leaked_tool_markup"}
	}
	return nil
}

// DefaultModelRetryConfig retries rate limits, gateway and server failures and dropped
// connections or streams, and replies with leaked tool-call syntax.
func DefaultModelRetryConfig() *adk.ModelRetryConfig {
	return &adk.ModelRetryConfig{
		MaxRetries:  len(rateLimitWaits),
		ShouldRetry: shouldRetryModelCall,
	}
}

// DefaultTypedModelRetryConfig is the AgenticMessage variant of DefaultModelRetryConfig.
func DefaultTypedModelRetryConfig[M adk.MessageType]() *adk.TypedModelRetryConfig[M] {
	return &adk.TypedModelRetryConfig[M]{
		MaxRetries:  transientRetries,
		IsRetryAble: func(_ context.Context, err error) bool { return isRetryableAPIError(err) },
	}
}
