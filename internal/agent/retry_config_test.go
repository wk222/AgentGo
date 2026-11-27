package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

func TestIsRetryableAPIError(t *testing.T) {
	retry := []string{
		"error, status code: 502, status: 502 Bad Gateway",
		"failed to receive stream chunk: stream error: stream ID 3; INTERNAL_ERROR; received from peer",
		"error, status code: 429, message: rate limit",
		"read tcp: connection reset by peer",
		"http2: server sent GOAWAY and closed the connection",
		"unexpected EOF",
		"error, status code: 504",
	}
	for _, m := range retry {
		if !isRetryableAPIError(errors.New(m)) {
			t.Errorf("%q must be retryable", m)
		}
	}
	for _, m := range []string{
		"error, status code: 401, message: API key 无效",
		"error, status code: 404 Not Found, message: unexpected end of JSON input",
		"error, status code: 400, message: 未知模型",
	} {
		if isRetryableAPIError(errors.New(m)) {
			t.Errorf("%q must not be retried", m)
		}
	}
	if isRetryableAPIError(nil) {
		t.Error("nil is not an error")
	}
}

// What the gateway of the live runs answered. A server error with "please try again later" in the body ended a run
// that had made 51 calls in 431 seconds, because only 502, 503 and 504 were retried; and a burst of rate-limit
// answers ended six runs of eighteen, because the five retries together waited about four seconds.
const (
	gateway500 = "error, status code: 500, status: 500 Internal Server Error, message: 模型服务异常，请稍后重试"
	gateway429 = "error, status code: 429, status: 429 Too Many Requests, message: 请求频率过高，请稍后再试"
)

func TestAServerErrorWithATryAgainLaterBodyIsRetried(t *testing.T) {
	for _, m := range []string{gateway500, "status code: 500", "HTTP 500 Internal Server Error", "status code: 529, overloaded"} {
		if classifyAPIError(errors.New(m)) != retryTransient {
			t.Errorf("%q must be retried as a transient failure", m)
		}
	}
	for _, m := range []string{
		"error, status code: 400, message: 请求体里的 max_tokens 超过 500",
		"error, status code: 401, message: API key 无效",
		"error, status code: 413, message: context length 5000 exceeded",
	} {
		if isRetryableAPIError(errors.New(m)) {
			t.Errorf("%q must not be retried", m)
		}
	}
}

// A gateway that has run out of budget answers with status 429 as well, but no wait lifts that: r26 of the live
// evaluation retried it eight times over two and a half minutes in six runs before showing the one sentence that
// mattered ("预算已超限，请联系管理员").
func TestAnExhaustedBudgetIsNotWaitedOut(t *testing.T) {
	for _, m := range []string{
		"error, status code: 429, status: 429 Too Many Requests, message: 预算已超限，请联系管理员",
		"error, status code: 429, message: 余额不足",
		"error, status code: 429, type: insufficient_quota, message: You exceeded your current quota",
		"429 budget exceeded",
	} {
		if isRetryableAPIError(errors.New(m)) {
			t.Errorf("%q must not be retried", m)
		}
		if d := shouldRetryModelCall(context.Background(), &adk.RetryContext{Err: errors.New(m), RetryAttempt: 1}); d != nil && d.Retry {
			t.Errorf("%q: the retry hook must not ask for another attempt", m)
		}
	}
	if classifyAPIError(errors.New(gateway429)) != retryRateLimited {
		t.Error("a plain rate limit is still waited out")
	}
}

func TestARateLimitIsWaitedOutNotJustRetried(t *testing.T) {
	ctx := context.Background()
	var last time.Duration
	var total time.Duration
	for attempt := 1; attempt <= len(rateLimitWaits); attempt++ {
		d := shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway429), RetryAttempt: attempt})
		if d == nil || !d.Retry {
			t.Fatalf("retry %d of a rate limit was not made", attempt)
		}
		if attempt == 1 && d.Backoff < 2*time.Second {
			t.Errorf("first wait %s: a rate limit is not over in less than two seconds", d.Backoff)
		}
		if floor := rateLimitWaits[attempt-1]; d.Backoff < floor || d.Backoff > floor+floor/4 {
			t.Errorf("wait %d is %s, want %s plus at most a quarter", attempt, d.Backoff, floor)
		}
		if rateLimitWaits[attempt-1] < last {
			t.Errorf("the schedule shortens at %d", attempt)
		}
		last = rateLimitWaits[attempt-1]
		total += d.Backoff
	}
	if total < time.Minute {
		t.Errorf("the retries wait %s in all; a limit counted per minute needs more than a minute", total)
	}
	if got := DefaultModelRetryConfig().MaxRetries; got != len(rateLimitWaits) {
		t.Errorf("MaxRetries %d, but the schedule has %d waits", got, len(rateLimitWaits))
	}
}

func TestOtherFailuresAreNotRetriedAsOftenAsARateLimit(t *testing.T) {
	ctx := context.Background()
	for attempt := 1; attempt <= len(rateLimitWaits); attempt++ {
		server := shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway500), RetryAttempt: attempt})
		if want := attempt <= transientRetries; (server != nil && server.Retry) != want {
			t.Errorf("retry %d of a server error: retried=%v, want %v", attempt, server != nil && server.Retry, want)
		}
		if server != nil && server.Retry && server.Backoff != 0 {
			t.Errorf("a server error uses the default backoff, got %s", server.Backoff)
		}
		limited := shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway429), RetryAttempt: attempt})
		if limited == nil || !limited.Retry {
			t.Errorf("retry %d of a rate limit was not made", attempt)
		}
	}
}

type recRetry struct{ lines []string }

func (o *recRetry) ModelRetrying(attempt, of int, wait time.Duration, reason string) {
	o.lines = append(o.lines, fmt.Sprintf("%s %d/%d wait>0=%v", reason, attempt, of, wait > 0))
}

// A rate limit can be waited out for two and a half minutes; the frontend has to be told, or it looks stuck.
func TestARetryIsAnnouncedToTheRunsObserver(t *testing.T) {
	obs := &recRetry{}
	ctx := WithRetryObserver(context.Background(), obs)
	shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway429), RetryAttempt: 2})
	shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway500), RetryAttempt: 1})
	shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New(gateway500), RetryAttempt: transientRetries + 1}) // gives up: nothing to announce
	shouldRetryModelCall(ctx, &adk.RetryContext{Err: errors.New("status code: 401, bad key"), RetryAttempt: 1})   // not retried
	want := []string{"rate_limited 2/8 wait>0=true", "transient 1/5 wait>0=false"}
	if fmt.Sprint(obs.lines) != fmt.Sprint(want) {
		t.Fatalf("announced %q, want %q", obs.lines, want)
	}
	// no observer bound: the decision is the same and nothing panics
	if d := shouldRetryModelCall(context.Background(), &adk.RetryContext{Err: errors.New(gateway429), RetryAttempt: 1}); d == nil || !d.Retry {
		t.Fatal("a rate limit must be retried with or without an observer")
	}
}

func TestShouldRetryModelCall(t *testing.T) {
	ctx := context.Background()
	tail := "</\uFF5CDSML\uFF5Cparameter>\n</\uFF5CDSML\uFF5Cinvoke>\n</\uFF5CDSML\uFF5Ctool_calls>"
	cases := []struct {
		name string
		rc   adk.RetryContext
		want bool
	}{
		{"leaked syntax, no structured call", adk.RetryContext{OutputMessage: &schema.Message{Content: tail}}, true},
		{"leaked syntax but a real call exists", adk.RetryContext{OutputMessage: &schema.Message{Content: tail, ToolCalls: []schema.ToolCall{{ID: "1"}}}}, false},
		{"normal reply", adk.RetryContext{OutputMessage: &schema.Message{Content: "你好"}}, false},
		{"transient error", adk.RetryContext{Err: errors.New("stream error: INTERNAL_ERROR")}, true},
		{"transient error with partial output", adk.RetryContext{Err: errors.New("502 Bad Gateway"), OutputMessage: &schema.Message{Content: "半句"}}, true},
		{"permanent error", adk.RetryContext{Err: errors.New("status code: 401")}, false},
		{"empty stream", adk.RetryContext{}, false},
	}
	for _, c := range cases {
		d := shouldRetryModelCall(ctx, &c.rc)
		got := d != nil && d.Retry
		if got != c.want {
			t.Errorf("%s: retry=%v, want %v", c.name, got, c.want)
		}
	}
}
