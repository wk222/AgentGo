package fastmodel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func sseServer(t *testing.T, deltas ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, d := range deltas {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", d)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// blockingServer answers the headers and then hangs, so a call can only end by
// its own budget or by the caller giving up.
func blockingServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	return srv
}

func TestGenerateReturnsTheText(t *testing.T) {
	srv := sseServer(t, "Fix ", "the login bug")
	svc := New(func() Settings { return testSettings(srv.URL) })

	res, err := svc.Generate(context.Background(), testTask())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res.Status != StatusOK || res.Text != "Fix the login bug" {
		t.Fatalf("result = %+v", res)
	}
	if res.Model != "test-model" || !res.Streamed {
		t.Fatalf("result = %+v", res)
	}

	st := svc.Stats()
	if st.Requests != 1 || st.OK != 1 || st.ByLabel["title"] != 1 || st.Model != "test-model" {
		t.Fatalf("stats = %+v", st)
	}
}

func TestSlowFirstTokenTimesOutWithoutText(t *testing.T) {
	srv := blockingServer(t)
	settings := testSettings(srv.URL)
	settings.FirstTokenBudget = 30 * time.Millisecond
	svc := New(func() Settings { return settings })

	res, err := svc.Generate(context.Background(), testTask())
	if err == nil {
		t.Fatal("a late first token must be an error")
	}
	if res.Status != StatusTimeout {
		t.Fatalf("result = %+v", res)
	}
	if res.Text != "" {
		t.Fatalf("a late call must not hand out text, got %q", res.Text)
	}
	if st := svc.Stats(); st.Timeouts != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestATaskMayAskForItsOwnBudget(t *testing.T) {
	srv := blockingServer(t)
	settings := testSettings(srv.URL)
	settings.FirstTokenBudget = 5 * time.Second
	settings.Timeout = 5 * time.Second
	svc := New(func() Settings { return settings })

	task := testTask()
	task.Timeout = 40 * time.Millisecond
	res, _ := svc.Generate(context.Background(), task)
	if res.Status != StatusTimeout {
		t.Fatalf("result = %+v", res)
	}
}

func TestTheCallerGivingUpIsNotATimeout(t *testing.T) {
	srv := blockingServer(t)
	settings := testSettings(srv.URL)
	settings.FirstTokenBudget = 5 * time.Second
	settings.Timeout = 5 * time.Second
	svc := New(func() Settings { return settings })

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	res, _ := svc.Generate(ctx, testTask())
	if res.Status != StatusCancelled {
		t.Fatalf("result = %+v", res)
	}
	if st := svc.Stats(); st.Cancelled != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestGenerateRejectsAnEmptyTask(t *testing.T) {
	svc := New(func() Settings { return testSettings("http://127.0.0.1:1") })
	res, err := svc.Generate(context.Background(), Task{System: "only a system message"})
	if err == nil {
		t.Fatal("a task without a user message must be an error")
	}
	if res.Status != StatusError {
		t.Fatalf("result = %+v", res)
	}
	if st := svc.Stats(); st.Requests != 0 {
		t.Fatalf("a rejected task must not enter the metrics: %+v", st)
	}
}

func TestATaskMayAskForItsOwnFirstTokenBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"late but welcome\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	settings := testSettings(srv.URL)
	settings.FirstTokenBudget = 30 * time.Millisecond
	settings.Timeout = 5 * time.Second
	svc := New(func() Settings { return settings })

	// Without the override the watchdog would cut this call off.
	task := testTask()
	task.FirstTokenBudget = 3 * time.Second
	res, err := svc.Generate(context.Background(), task)
	if err != nil {
		t.Fatalf("a task that asked for a longer first-token budget must not be cut off: %v", err)
	}
	if res.Status != StatusOK || res.Text != "late but welcome" {
		t.Fatalf("result = %+v", res)
	}
}

func TestAvailable(t *testing.T) {
	ready := New(func() Settings { return testSettings("http://x") })
	if !ready.Available() {
		t.Fatal("a fully configured channel must be available")
	}
	for name, s := range map[string]Settings{
		"no base":  {APIKey: "k", Model: "m"},
		"no key":   {APIBase: "http://x", Model: "m"},
		"no model": {APIBase: "http://x", APIKey: "k"},
	} {
		if New(func() Settings { return s }).Available() {
			t.Fatalf("%s: an incomplete channel must not be available", name)
		}
	}
}

func TestStatsNamesTheChannelInUse(t *testing.T) {
	settings := testSettings("http://127.0.0.1:1")
	settings.Dedicated = true
	svc := New(func() Settings { return settings })
	if st := svc.Stats(); !st.Dedicated || st.Model != "test-model" {
		t.Fatalf("stats = %+v", st)
	}
}
