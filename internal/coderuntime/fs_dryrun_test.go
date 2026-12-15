package coderuntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dryFixture builds a workspace with one existing file and returns the tools.
func dryFixture(t *testing.T) (tools *fsTools, dir, existing string) {
	t.Helper()
	dir = t.TempDir()
	existing = filepath.Join(dir, "a.txt")
	if err := os.WriteFile(existing, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools = &fsTools{opts: FSOptions{WorkDir: dir}, root: dir, viewed: map[string]fileFingerprint{}}
	return tools, dir, existing
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The whole contract in one test: a dry run reports the change and the file on
// disk is byte-for-byte what it was.
func TestDryRunEditReportsTheDiffAndWritesNothing(t *testing.T) {
	tools, _, path := dryFixture(t)
	before := readFile(t, path)
	tools.markViewed("s1", path)

	res, err := tools.edit(context.Background(), "s1", "c1", editArgs{
		FilePath: path, OldString: "beta", NewString: "BETA", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("dry run should not fail: %s", res.Content)
	}
	for _, want := range []string{"Dry run", "+1", "-1", "-beta", "+BETA"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("preview should mention %q:\n%s", want, res.Content)
		}
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("a dry run must not touch the file:\nbefore=%q\nafter =%q", before, got)
	}
}

// A dry run of a new file must not create it, nor its parent folders.
func TestDryRunCreateMakesNoDirectories(t *testing.T) {
	tools, dir, _ := dryFixture(t)
	target := filepath.Join(dir, "new", "nested", "b.txt")

	res, err := tools.write(context.Background(), "s1", "c1", writeArgs{
		FilePath: target, Content: "hello\nworld\n", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "/dev/null") {
		t.Errorf("a new file should diff against /dev/null:\n%s", res.Content)
	}
	if _, statErr := os.Stat(filepath.Dir(target)); !os.IsNotExist(statErr) {
		t.Fatalf("dry run created %s", filepath.Dir(target))
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("dry run created %s", target)
	}
}

// A dry run runs the real checks: an unviewed file is still refused, so the
// preview cannot be used to sidestep the freshness rule.
func TestDryRunStillRequiresAView(t *testing.T) {
	tools, _, path := dryFixture(t)

	res, err := tools.edit(context.Background(), "s1", "c1", editArgs{
		FilePath: path, OldString: "beta", NewString: "BETA", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("an unviewed file must still be refused: %s", res.Content)
	}
}

// The secret guard runs before the preview too: a dry run may not be used to read
// back a credential-shaped payload.
func TestDryRunKeepsTheSecretGuard(t *testing.T) {
	tools, dir, _ := dryFixture(t)
	target := filepath.Join(dir, "leak.txt")

	res, err := tools.write(context.Background(), "s1", "c1", writeArgs{
		FilePath: target, Content: "aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("the guard must still refuse this: %s", res.Content)
	}
}

// Dry run of an unchanged file says so instead of printing an empty diff.
func TestDryRunOfAnIdenticalWriteSaysNothingWouldChange(t *testing.T) {
	tools, _, path := dryFixture(t)
	tools.markViewed("s1", path)
	before := readFile(t, path)

	res, err := tools.write(context.Background(), "s1", "c1", writeArgs{
		FilePath: path, Content: before, DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("an identical write is not an error in a dry run: %s", res.Content)
	}
	if !strings.Contains(res.Content, "change nothing") {
		t.Errorf("expected a no-op message, got:\n%s", res.Content)
	}
}

// multiedit's preview is the combined result, and it reports failed edits too.
func TestDryRunMultiEditPreviewsTheCombinedResult(t *testing.T) {
	tools, _, path := dryFixture(t)
	tools.markViewed("s1", path)
	before := readFile(t, path)

	res, err := tools.multiEdit(context.Background(), "s1", "c1", multiEditArgs{
		FilePath: path,
		Edits: []multiEditOp{
			{OldString: "alpha", NewString: "ALPHA"},
			{OldString: "does-not-exist", NewString: "x"},
			{OldString: "gamma", NewString: "GAMMA"},
		},
		ContinueOnError: true,
		DryRun:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"+ALPHA", "+GAMMA", "edit 2 not applied"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("preview should mention %q:\n%s", want, res.Content)
		}
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("a dry run must not touch the file: %q", got)
	}
}

// CRLF files keep their endings, so the preview must compare against the real
// previous bytes rather than the LF-normalised working text.
func TestDryRunKeepsCRLFOutOfTheDiff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crlf.txt")
	if err := os.WriteFile(path, []byte("one\r\ntwo\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := &fsTools{opts: FSOptions{WorkDir: dir}, root: dir, viewed: map[string]fileFingerprint{}}
	tools.markViewed("s1", path)

	res, err := tools.edit(context.Background(), "s1", "c1", editArgs{
		FilePath: path, OldString: "two", NewString: "TWO", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "\r") {
		t.Errorf("the preview should not carry carriage returns:\n%q", res.Content)
	}
	if got := readFile(t, path); got != "one\r\ntwo\r\n" {
		t.Fatalf("file changed: %q", got)
	}
}
