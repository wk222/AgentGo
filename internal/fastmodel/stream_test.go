package fastmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testSettings(base string) Settings {
	return Settings{
		APIBase:          base,
		APIKey:           "test-key",
		Model:            "test-model",
		Stream:           true,
		MaxTokens:        64,
		Temperature:      0.1,
		FirstTokenBudget: 200 * time.Millisecond,
		Timeout:          time.Second,
	}
}

func testTask() Task {
	return Task{System: "you name things", User: "name this session", Label: "title"}
}

func TestGenerateStreamsAndReportsTheFirstToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, delta := range []string{"Fix ", "the ", "login bug"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", delta)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var firstTokens int
	res, err := generate(context.Background(), testSettings(srv.URL), testTask(), func() { firstTokens++ })
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if res.Text != "Fix the login bug" {
		t.Fatalf("text = %q", res.Text)
	}
	if !res.Streamed {
		t.Fatal("a server-sent event answer must be reported as streamed")
	}
	if firstTokens != 1 {
		t.Fatalf("first token reported %d times, want 1", firstTokens)
	}
	if res.FirstTokenMS < 0 || res.TotalMS < res.FirstTokenMS {
		t.Fatalf("timings are inconsistent: first=%d total=%d", res.FirstTokenMS, res.TotalMS)
	}
}

func TestGenerateSendsTheTaskParameters(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"x"}}]}`)
	}))
	defer srv.Close()

	task := testTask()
	task.MaxTokens = 32
	task.Stop = []string{"\n\n"}
	if _, err := generate(context.Background(), testSettings(srv.URL), task, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, want := range []string{
		`"stream":true`, `"max_tokens":32`, `"temperature":0.1`, `"stop":["\n\n"]`,
		`"model":"test-model"`, `"role":"system"`, `"role":"user"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("request body is missing %s: %s", want, body)
		}
	}
}

func TestGenerateFallsBackToTheChannelMaxTokens(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"x"}}]}`)
	}))
	defer srv.Close()

	if _, err := generate(context.Background(), testSettings(srv.URL), testTask(), nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if !strings.Contains(body, `"max_tokens":64`) {
		t.Fatalf("the channel default must apply when the task asks for none: %s", body)
	}
}

func TestGenerateRetriesWithoutStreamWhenTheGatewayRejectsIt(t *testing.T) {
	var streamAttempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload chatPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode: %v", err)
		}
		if payload.Stream {
			streamAttempts++
			http.Error(w, "stream not supported", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"fallback"}}]}`)
	}))
	defer srv.Close()

	res, err := generate(context.Background(), testSettings(srv.URL), testTask(), nil)
	if err != nil {
		t.Fatalf("a gateway without streaming must not cost the task: %v", err)
	}
	if streamAttempts != 1 {
		t.Fatalf("stream attempts = %d, want 1", streamAttempts)
	}
	if res.Text != "fallback" || res.Streamed {
		t.Fatalf("res = %+v", res)
	}
}

func TestGenerateDoesNotRetryAServerError(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "upstream down", http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := generate(context.Background(), testSettings(srv.URL), testTask(), nil)
	if err == nil {
		t.Fatal("a 500 must be an error")
	}
	if calls != 1 {
		t.Fatalf("a 500 must not be retried, calls = %d", calls)
	}
	var se *statusError
	if !errors.As(err, &se) || se.Code != http.StatusInternalServerError {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateReportsAStreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"error\":{\"message\":\"rate limited\"}}\n\n")
	}))
	defer srv.Close()

	_, err := generate(context.Background(), testSettings(srv.URL), testTask(), nil)
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateStopsWhenTheContextIsCancelled(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-release
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if _, err := generate(ctx, testSettings(srv.URL), testTask(), nil); err == nil {
		t.Fatal("a cancelled call must fail")
	}
}

func TestGenerateNeedsAChannel(t *testing.T) {
	for name, s := range map[string]Settings{
		"no base":  {APIKey: "k", Model: "m"},
		"no key":   {APIBase: "http://x", Model: "m"},
		"no model": {APIBase: "http://x", APIKey: "k"},
	} {
		if _, err := generate(context.Background(), s, testTask(), nil); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestChatCompletionsURL(t *testing.T) {
	cases := map[string]string{
		"http://x/v1":                      "http://x/v1/chat/completions",
		"http://x/v1/":                     "http://x/v1/chat/completions",
		"http://x/v1/chat/completions":     "http://x/v1/chat/completions",
		"  http://x/v1/chat/completions  ": "http://x/v1/chat/completions",
	}
	for in, want := range cases {
		if got := chatCompletionsURL(in); got != want {
			t.Fatalf("chatCompletionsURL(%q) = %q, want %q", in, got, want)
		}
	}
}
