package governance

import (
	"context"
	"strings"
	"testing"
)

// The bug this file pins: the loop guard used to count calls of a TOOL, so reading
// eight different files tripped it. Eight calls of `view` on eight files is healthy
// work; only the same call repeated is a loop.

func loopTestPolicy(t *testing.T, threshold int) Policy {
	t.Helper()
	p := BuildPolicy("open", t.TempDir())
	p.Control.StuckLoopKillThreshold = threshold
	p.Control.MaxCallsPerTool = 0 // this test is about the loop guard only
	return p
}

// Eight reads of eight different files are eight different calls.
func TestReadingManyFilesIsNotALoop(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	p := loopTestPolicy(t, 4)
	root := "run-a"

	for i := 0; i < 8; i++ {
		args := `{"file_path":"file` + string(rune('a'+i)) + `.go"}`
		if _, err := q.admitExecution(context.Background(), root, "view", RiskLow, p, "", "", CallSignature("view", args)); err != nil {
			t.Fatalf("read %d of a different file should be allowed: %v", i+1, err)
		}
	}
}

// The same call with the same arguments repeated does trip it.
func TestRepeatingTheIdenticalCallIsBlocked(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	p := loopTestPolicy(t, 3)
	root := "run-b"
	args := `{"file_path":"same.go"}`

	var lastErr error
	for i := 0; i < 5; i++ {
		_, lastErr = q.admitExecution(context.Background(), root, "view", RiskLow, p, "", "", CallSignature("view", args))
		if lastErr != nil {
			break
		}
	}
	if lastErr == nil {
		t.Fatal("repeating one identical call must eventually be blocked")
	}
	if !strings.Contains(lastErr.Error(), "stuck tool loop") {
		t.Fatalf("unexpected error: %v", lastErr)
	}
}

// Two spellings of the same arguments are the same call; a guard that misses this
// can be walked around by reformatting the JSON.
func TestCallSignatureIgnoresJSONWhitespace(t *testing.T) {
	a := CallSignature("view", `{"file_path":"x.go","limit":10}`)
	b := CallSignature("view", "{ \"file_path\" : \"x.go\" ,\n \"limit\" : 10 }")
	if a != b {
		t.Fatalf("whitespace should not change the signature:\n%q\n%q", a, b)
	}
}

// Different tools with identical arguments are different calls.
func TestCallSignatureSeparatesTools(t *testing.T) {
	args := `{"path":"x"}`
	if CallSignature("view", args) == CallSignature("write", args) {
		t.Fatal("the tool name is part of the call's identity")
	}
}

// A tool name is required; an empty one produces no signature, which the guard
// treats as "cannot compare" rather than "matches everything".
func TestCallSignatureIsEmptyWithoutATool(t *testing.T) {
	if got := CallSignature("", `{}`); got != "" {
		t.Fatalf("got %q", got)
	}
}

// Rows written before this change have no signature and must never match, or an
// upgrade could retroactively block a run that is behaving fine.
func TestOldRowsWithNoSignatureNeverTripTheGuard(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	p := loopTestPolicy(t, 2)
	root := "run-legacy"

	// Record calls the way the old code did: no signature.
	for i := 0; i < 5; i++ {
		if _, err := q.admitExecution(context.Background(), root, "view", RiskLow, p, "", "", ""); err != nil {
			t.Fatalf("a row with no signature must not be counted: %v", err)
		}
	}
}

// The per-tool rate limit still counts the tool, because that limit is about
// volume and is right to fire on eight calls whatever their arguments.
func TestTheRateLimitStillCountsTheTool(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	p := BuildPolicy("open", t.TempDir())
	p.Control.MaxCallsPerTool = 3
	p.Control.StuckLoopKillThreshold = 0

	var lastErr error
	for i := 0; i < 5; i++ {
		args := `{"file_path":"file` + string(rune('a'+i)) + `.go"}`
		_, lastErr = q.admitExecution(context.Background(), "run-c", "view", RiskLow, p, "", "", CallSignature("view", args))
		if lastErr != nil {
			break
		}
	}
	if lastErr == nil {
		t.Fatal("the per-tool rate limit should still count calls of the tool")
	}
	if !strings.Contains(lastErr.Error(), "rate limit") {
		t.Fatalf("unexpected error: %v", lastErr)
	}
}
