package coderuntime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyRangeEditsUTF16AndDryRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	before := "package main\n// 中文😀\nfunc OldName() {}\n"
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	tools, apply := NewFSToolsWithRangeEditApplier(FSOptions{WorkDir: dir})
	if len(tools) == 0 || apply == nil {
		t.Fatal("tools or range applier missing")
	}
	files := []FileRangeEdits{{FilePath: path, Edits: []RangeTextEdit{{
		StartLine: 2, StartCharacter: 5, EndLine: 2, EndCharacter: 12,
		NewText: "NewName", ExpectedOld: "OldName",
	}}}}

	res, err := apply(context.Background(), "s", "c", files, true, "lsp_rename", "preview")
	if err != nil || res.IsError {
		t.Fatalf("dry run: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Content, "-func OldName() {}") || !strings.Contains(res.Content, "+func NewName() {}") {
		t.Fatalf("dry run diff missing replacement:\n%s", res.Content)
	}
	dryAudit := rangePatchAuditFromOutput(t, res.Content)
	if !dryAudit.DryRun || dryAudit.Hash == "" || dryAudit.Ranges != 1 || len(dryAudit.Files) != 1 {
		t.Fatalf("dry-run patch audit missing or wrong: %+v\n%s", dryAudit, res.Content)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != before {
		t.Fatalf("dry run wrote the file")
	}

	res, err = apply(context.Background(), "s", "c", files, false, "lsp_rename", "apply")
	if err != nil || res.IsError {
		t.Fatalf("apply: err=%v res=%+v", err, res)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "func NewName() {}") {
		t.Fatalf("rename not applied: %q", raw)
	}
	realAudit := rangePatchAuditFromOutput(t, res.Content)
	if realAudit.DryRun || realAudit.Hash != dryAudit.Hash || realAudit.Added != 1 || realAudit.Removed != 1 {
		t.Fatalf("real patch audit should reuse the preview hash with dry_run false: real=%+v dry=%+v", realAudit, dryAudit)
	}
}

type testRangePatchAudit struct {
	DryRun  bool     `json:"dry_run"`
	Files   []string `json:"files"`
	Hash    string   `json:"hash"`
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Ranges  int      `json:"ranges"`
}

func rangePatchAuditFromOutput(t *testing.T, output string) testRangePatchAudit {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Patch audit: ") {
			continue
		}
		var audit testRangePatchAudit
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "Patch audit: ")), &audit); err != nil {
			t.Fatalf("patch audit is not valid JSON: %v", err)
		}
		return audit
	}
	t.Fatalf("patch audit trailer missing from output:\n%s", output)
	return testRangePatchAudit{}
}

func TestApplyRangeEditsRejectsWrongExpectedTextAndOverlap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	before := "package main\nfunc OldName() {}\n"
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	_, apply := NewFSToolsWithRangeEditApplier(FSOptions{WorkDir: dir})
	bad := []FileRangeEdits{{FilePath: path, Edits: []RangeTextEdit{{
		StartLine: 1, StartCharacter: 5, EndLine: 1, EndCharacter: 12,
		NewText: "NewName", ExpectedOld: "Different",
	}}}}
	res, err := apply(context.Background(), "s", "c", bad, false, "lsp_rename", "apply")
	if err != nil || !res.IsError || !strings.Contains(res.Content, "expected the range") {
		t.Fatalf("wrong expected text not rejected: err=%v res=%+v", err, res)
	}

	overlap := []FileRangeEdits{{FilePath: path, Edits: []RangeTextEdit{
		{StartLine: 1, StartCharacter: 5, EndLine: 1, EndCharacter: 10, NewText: "x"},
		{StartLine: 1, StartCharacter: 8, EndLine: 1, EndCharacter: 12, NewText: "y"},
	}}}
	res, err = apply(context.Background(), "s", "c", overlap, false, "lsp_rename", "apply")
	if err != nil || !res.IsError || !strings.Contains(res.Content, "overlapping") {
		t.Fatalf("overlap not rejected: err=%v res=%+v", err, res)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != before {
		t.Fatalf("rejected transaction wrote the file")
	}
}
