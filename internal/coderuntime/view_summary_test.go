package coderuntime

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// The summary says what a view call showed, from the numbers it counted. These tests run the real tool on real
// files, and check the line against the header the model reads, so the two cannot drift.

func lines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestViewSummaryOfAShortFileSaysHowLongItIs(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	r := e.view(e.seed("short.txt", lines(12)))
	if r.Summary != "共 12 行" {
		t.Fatalf("summary = %q", r.Summary)
	}
}

func TestViewSummaryOfACutSliceSaysWhichLinesAndThatItGoesOn(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	r := e.view(e.seed("long.txt", lines(250)))
	if r.Summary != "第 1–200 行，后面还有" {
		t.Fatalf("summary = %q", r.Summary)
	}
	// The header the model reads says the same lines.
	if !strings.Contains(r.Content, "(lines 1-200)") {
		t.Fatalf("the model's header no longer says lines 1-200:\n%.200s", r.Content)
	}
}

func TestViewSummaryOfTheLastSliceSaysItReachedTheEnd(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("long.txt", lines(250))
	r := e.call("view", map[string]any{"file_path": p, "offset": 200})
	if r.Summary != "第 201–250 行，到文件末尾" {
		t.Fatalf("summary = %q", r.Summary)
	}
}

func TestViewSummaryOfAnEmptyFileAndOfPastTheEnd(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	if r := e.view(e.seed("empty.txt", "")); r.Summary != "文件是空的" {
		t.Fatalf("empty: summary = %q", r.Summary)
	}
	p := e.seed("short.txt", "a\nb\n")
	if r := e.call("view", map[string]any{"file_path": p, "offset": 50}); r.Summary != "已到文件末尾" {
		t.Fatalf("past the end: summary = %q", r.Summary)
	}
}

func TestAFailedViewHasNoSummary(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	for name, r := range map[string]ToolResult{
		"missing":   e.view(e.path("nope.txt")),
		"directory": e.view(e.dir),
		"no path":   e.call("view", map[string]any{}),
	} {
		if !r.IsError || r.Summary != "" {
			t.Errorf("%s: a failure must not look like a finding: error=%v summary=%q", name, r.IsError, r.Summary)
		}
	}
}

// The slot is how a summary gets from the tool to where the call is reported.
func TestASummaryReportedInACallsContextComesBackFromItsSlot(t *testing.T) {
	ctx, slot := WithSummarySlot(context.Background())
	ReportSummary(ctx, "3 处匹配")
	if got := slot.Text(); got != "3 处匹配" {
		t.Fatalf("slot = %q", got)
	}
}

func TestReportingWithoutASlotOrWithNothingIsHarmless(t *testing.T) {
	ReportSummary(context.Background(), "nobody is listening") // no slot: must not panic
	ctx, slot := WithSummarySlot(context.Background())
	ReportSummary(ctx, "first")
	ReportSummary(ctx, "") // an empty summary must not wipe a real one
	if got := slot.Text(); got != "first" {
		t.Fatalf("slot = %q, want first", got)
	}
	var none *SummarySlot
	if none.Text() != "" {
		t.Fatal("a nil slot reads as empty")
	}
}

// Calls run in parallel, each with its own slot: one call's summary must never turn up on another.
func TestParallelCallsKeepTheirOwnSummaries(t *testing.T) {
	const n = 32
	var wg sync.WaitGroup
	got := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, slot := WithSummarySlot(context.Background())
			ReportSummary(ctx, fmt.Sprintf("call %d", i))
			got[i] = slot.Text()
		}(i)
	}
	wg.Wait()
	for i, g := range got {
		if g != fmt.Sprintf("call %d", i) {
			t.Fatalf("call %d read %q", i, g)
		}
	}
}
