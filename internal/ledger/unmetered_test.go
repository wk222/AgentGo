package ledger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A gateway that reports no usage must not look like a free call. The count of
// unmetered calls is what makes the gap visible.
func TestCallsWithoutUsageAreCountedAsUnmetered(t *testing.T) {
	tr := NewModelUsageTracer(t.TempDir(), time.Hour)
	t.Cleanup(func() { _ = tr.Close() })

	// Two calls the provider metered, one it did not.
	tr.Record("m1", "key", 1000, 0, 200, 0, 0)
	tr.Record("m1", "key", 1200, 0, 300, 0, 0)
	tr.Record("m1", "key", 0, 0, 0, 0, 0)

	day := time.Now().Format("2006-01-02")
	sum, err := tr.GetDailySummary(day)
	if err != nil {
		t.Fatal(err)
	}
	var got *DailyModelUsage
	for _, v := range sum {
		got = v
	}
	if got == nil {
		t.Fatal("no usage recorded")
	}
	if got.Calls != 3 {
		t.Errorf("Calls = %d, want 3", got.Calls)
	}
	if got.UnmeteredCalls != 1 {
		t.Errorf("UnmeteredCalls = %d, want 1", got.UnmeteredCalls)
	}
	if got.PromptTokens != 2200 || got.CompletionTokens != 500 {
		t.Errorf("metered tokens should be unaffected: prompt=%d completion=%d", got.PromptTokens, got.CompletionTokens)
	}
}

// The count survives a flush, so a page read after the rollup still says which
// calls went unmetered.
func TestUnmeteredCountSurvivesAFlush(t *testing.T) {
	dir := t.TempDir()
	tr := NewModelUsageTracer(dir, time.Hour)

	tr.Record("m1", "key", 0, 0, 0, 0, 0)
	if err := tr.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = tr.Close()

	// A second tracer over the same directory, the way a restart reads the day.
	again := NewModelUsageTracer(dir, time.Hour)
	t.Cleanup(func() { _ = again.Close() })
	sum, err := again.GetDailySummary(time.Now().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, v := range sum {
		total += v.UnmeteredCalls
	}
	if total != 1 {
		t.Fatalf("UnmeteredCalls after a flush = %d, want 1", total)
	}
}

// A metered call never counts as unmetered, even when one counter is zero: a
// prompt-only or completion-only report is still a report.
func TestAPartiallyMeteredCallIsNotUnmetered(t *testing.T) {
	for _, c := range []struct{ prompt, completion int }{
		{100, 0},
		{0, 50},
	} {
		tr := NewModelUsageTracer(t.TempDir(), time.Hour)
		tr.Record("m1", "key", c.prompt, 0, c.completion, 0, 0)
		sum, err := tr.GetDailySummary(time.Now().Format("2006-01-02"))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range sum {
			if v.UnmeteredCalls != 0 {
				t.Errorf("prompt=%d completion=%d: UnmeteredCalls = %d, want 0", c.prompt, c.completion, v.UnmeteredCalls)
			}
		}
		_ = tr.Close()
	}
}

// Sanity: the rollup file is still where readDay expects it.
func TestTheRollupFileStaysAtTheSamePlace(t *testing.T) {
	dir := t.TempDir()
	tr := NewModelUsageTracer(dir, time.Hour)
	tr.Record("m1", "key", 10, 0, 5, 0, 0)
	if err := tr.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = tr.Close()

	path := filepath.Join(dir, time.Now().Format("2006-01-02")+".json")
	if _, err := os.ReadFile(path); err != nil {
		t.Fatalf("expected the rollup at %s: %v", path, err)
	}
}
