package coderuntime

// Range-edit transactions are the write side of structured refactors.
//
// Unlike edit/multiedit, the caller does not search for a string. It supplies
// exact LSP-style ranges produced from the current document. The transaction
// validates those ranges against the bytes read from disk, converts them into
// complete new file contents, previews them as one combined diff, and only then
// writes. Existing files are not required to have been viewed first because the
// freshness check here is stronger than the view protocol: every file is
// re-read immediately before writing and must still equal the bytes used to
// resolve the ranges.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// RangeTextEdit is one UTF-16 LSP-style text edit. Lines and characters are
// zero-based. ExpectedOld, when set, must exactly equal the bytes currently in
// the range; rename uses it to make sure the server is editing the symbol the
// user asked for rather than a look-alike range.
type RangeTextEdit struct {
	StartLine      int    `json:"start_line"`
	StartCharacter int    `json:"start_character"`
	EndLine        int    `json:"end_line"`
	EndCharacter   int    `json:"end_character"`
	NewText        string `json:"new_text"`
	ExpectedOld    string `json:"expected_old,omitempty"`
}

// FileRangeEdits groups the edits for one file.
type FileRangeEdits struct {
	FilePath string          `json:"file_path"`
	Edits    []RangeTextEdit `json:"edits"`
}

// RangeEditApplier applies a validated set of file range edits as one
// transaction. dryRun returns the combined preview without writing.
type RangeEditApplier func(ctx context.Context, sessionID, callID string, files []FileRangeEdits, dryRun bool, toolName, description string) (ToolResult, error)

type resolvedRangeEdit struct {
	edit       RangeTextEdit
	start, end int
	old        string
}

func (t *fsTools) applyRangeEdits(ctx context.Context, sessionID, callID string, files []FileRangeEdits, dryRun bool, toolName, description string) (ToolResult, error) {
	if len(files) == 0 {
		return errResult("No file edits were supplied; nothing was written."), nil
	}
	if toolName == "" {
		toolName = "range_edit"
	}
	paths := make([]string, 0, len(files))
	seen := map[string]bool{}
	for i, f := range files {
		if strings.TrimSpace(f.FilePath) == "" {
			return errResult(fmt.Sprintf("files[%d].file_path is required; nothing was written.", i)), nil
		}
		if len(f.Edits) == 0 {
			return errResult(f.FilePath + " has no edits; nothing was written."), nil
		}
		p := t.resolve(f.FilePath)
		key := lockKey(p)
		if seen[key] {
			return errResult(p + " occurs more than once in the edit transaction; nothing was written."), nil
		}
		seen[key] = true
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return lockKey(paths[i]) < lockKey(paths[j]) })

	releases := make([]func(), 0, len(paths))
	defer func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}()
	for _, p := range paths {
		release, err := t.locks.acquire(ctx, lockKey(p))
		if err != nil {
			return ToolResult{}, err
		}
		releases = append(releases, release)
	}

	pending := make([]*pendingFileEdit, 0, len(files))
	for _, f := range files {
		p, refusal, err := t.prepareRangeFileEdit(f)
		if refusal != nil || err != nil {
			if refusal != nil {
				return *refusal, nil
			}
			return ToolResult{}, err
		}
		if p != nil {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 {
		return errResult("The range edits would not change any file; nothing was written."), nil
	}

	for _, p := range pending {
		if r := t.guardContent(p.path, string(p.before), string(p.after)); r != nil {
			return *r, nil
		}
	}
	if description == "" {
		description = fmt.Sprintf("Apply structured range edits to %s", plural(len(pending), "file", "files"))
	}
	req := FSRequest{SessionID: sessionID, CallID: callID, Tool: toolName, Action: "write", Path: pending[0].path, Description: description, DryRun: dryRun}
	if !t.approve(ctx, req) {
		return errResult(refusedByUser), nil
	}
	audit := makeRangePatchAudit(toolName, pending, dryRun)
	if dryRun {
		return okResult(appendRangePatchAudit(multiFilePreview(pending), audit)), nil
	}
	ctx = WithPatchHash(ctx, audit.Hash)

	written := make([]*pendingFileEdit, 0, len(pending))
	rollback := func() {
		for i := len(written) - 1; i >= 0; i-- {
			p := written[i]
			_ = os.WriteFile(p.path, p.before, 0o644)
		}
	}
	for _, p := range pending {
		now, err := os.ReadFile(p.path)
		if err != nil {
			rollback()
			return errResult(fmt.Sprintf("Transaction aborted before writing %s: cannot re-read it (%v). Earlier writes were rolled back.", p.path, err)), nil
		}
		if !bytes.Equal(now, p.before) {
			rollback()
			return errResult("Transaction aborted before writing " + p.path + ": it changed after the language-server edit was validated. Earlier writes were rolled back. Run the rename again so the language server produces fresh ranges."), nil
		}
		if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
			rollback()
			return errResult(fmt.Sprintf("Transaction aborted before writing %s: cannot create its parent folders (%v). Earlier writes were rolled back.", p.path, err)), nil
		}
		t.backupBeforeOverwrite(p.path)
		if err := os.WriteFile(p.path, p.after, 0o644); err != nil {
			rollback()
			return errResult(fmt.Sprintf("Transaction aborted while writing %s: %v. Earlier writes were rolled back.", p.path, err)), nil
		}
		written = append(written, p)
	}
	for _, p := range pending {
		c := change{tool: toolName, path: p.path, desc: description, before: p.before, existed: true, readOK: true, after: p.after}
		t.record(ctx, sessionID, callID, c)
		t.markViewed(sessionID, p.path)
	}

	var diagnostics []string
	for _, p := range pending {
		if msg := t.afterChange(ctx, sessionID, callID, p.path); msg != "" {
			diagnostics = append(diagnostics, msg)
		}
	}
	out := fmt.Sprintf("Applied structured edits to %s in one transaction: %s.", plural(len(pending), "file", "files"), multiFileNames(pending))
	if len(diagnostics) > 0 {
		out += "\n\nDiagnostics after the change:\n" + strings.Join(diagnostics, "\n")
	}
	return okResult(appendRangePatchAudit(out, audit)), nil
}

type rangePatchAudit struct {
	Kind    string   `json:"kind"`
	DryRun  bool     `json:"dry_run"`
	Files   []string `json:"files"`
	Hash    string   `json:"hash"`
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Edits   int      `json:"edits"`
	Ranges  int      `json:"ranges"`
	Summary string   `json:"summary"`
}

type canonicalRangePatchFile struct {
	FilePath string          `json:"file_path"`
	Edits    []RangeTextEdit `json:"edits"`
}

// makeRangePatchAudit fingerprints the validated workspace edit, not merely
// the caller's rename request. The hash deliberately excludes dry_run so a
// preview and the later real execution of the same patch share one identity;
// the separate dry_run field carries the execution mode.
func makeRangePatchAudit(toolName string, pending []*pendingFileEdit, dryRun bool) rangePatchAudit {
	if toolName == "" {
		toolName = "range_edit"
	}
	ordered := append([]*pendingFileEdit(nil), pending...)
	sort.Slice(ordered, func(i, j int) bool { return lockKey(ordered[i].path) < lockKey(ordered[j].path) })
	canonicalFiles := make([]canonicalRangePatchFile, 0, len(ordered))
	files := make([]string, 0, len(ordered))
	added, removed, edits := 0, 0, 0
	for _, p := range ordered {
		rangeEdits := append([]RangeTextEdit(nil), p.rangeEdits...)
		sort.Slice(rangeEdits, func(i, j int) bool {
			if rangeEdits[i].StartLine != rangeEdits[j].StartLine {
				return rangeEdits[i].StartLine < rangeEdits[j].StartLine
			}
			if rangeEdits[i].StartCharacter != rangeEdits[j].StartCharacter {
				return rangeEdits[i].StartCharacter < rangeEdits[j].StartCharacter
			}
			if rangeEdits[i].EndLine != rangeEdits[j].EndLine {
				return rangeEdits[i].EndLine < rangeEdits[j].EndLine
			}
			return rangeEdits[i].EndCharacter < rangeEdits[j].EndCharacter
		})
		canonicalFiles = append(canonicalFiles, canonicalRangePatchFile{FilePath: p.path, Edits: rangeEdits})
		files = append(files, p.path)
		for _, e := range rangeEdits {
			edits++
			added += patchAuditLineCount(e.NewText)
			removed += patchAuditLineCount(e.ExpectedOld)
		}
	}
	canonical := struct {
		Tool  string                    `json:"tool"`
		Files []canonicalRangePatchFile `json:"files"`
	}{Tool: toolName, Files: canonicalFiles}
	b, _ := json.Marshal(canonical)
	sum := sha256.Sum256(b)
	return rangePatchAudit{
		Kind: toolName, DryRun: dryRun, Files: files, Hash: hex.EncodeToString(sum[:]),
		Added: added, Removed: removed, Edits: edits, Ranges: edits,
		Summary: fmt.Sprintf("%d file%s, %d edit%s, +%d/-%d lines", len(files), pluralSuffix(len(files)), edits, pluralSuffix(edits), added, removed),
	}
}

func appendRangePatchAudit(output string, audit rangePatchAudit) string {
	b, err := json.Marshal(audit)
	if err != nil || audit.Hash == "" {
		return output
	}
	nl := string([]byte{10})
	return output + nl + nl + "Patch audit: " + string(b)
}

func patchAuditLineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (t *fsTools) prepareRangeFileEdit(f FileRangeEdits) (*pendingFileEdit, *ToolResult, error) {
	path := t.resolve(f.FilePath)
	if t.outsideWorkDir(path) {
		r := errResult(path + " is outside the workspace; structured edits are limited to the workspace.")
		return nil, &r, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		r := errResult(fmt.Sprintf("Cannot apply structured edits to %s: %v.", path, err))
		return nil, &r, nil
	}
	if info.IsDir() {
		r := isDirectory(path)
		return nil, &r, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	text := string(raw)
	resolved := make([]resolvedRangeEdit, 0, len(f.Edits))
	for i, e := range f.Edits {
		start, end, err := rangeByteOffsets(text, e)
		if err != nil {
			r := errResult(fmt.Sprintf("%s edit %d has an invalid range: %v. Nothing was written.", path, i+1, err))
			return nil, &r, nil
		}
		old := text[start:end]
		if e.ExpectedOld != "" && old != e.ExpectedOld {
			r := errResult(fmt.Sprintf("%s edit %d expected the range to contain %q but it contains %q. Nothing was written.", path, i+1, e.ExpectedOld, old))
			return nil, &r, nil
		}
		resolved = append(resolved, resolvedRangeEdit{edit: e, start: start, end: end, old: old})
	}
	sort.Slice(resolved, func(i, j int) bool {
		if resolved[i].start == resolved[j].start {
			return resolved[i].end < resolved[j].end
		}
		return resolved[i].start < resolved[j].start
	})
	for i := 1; i < len(resolved); i++ {
		prev, cur := resolved[i-1], resolved[i]
		if cur.start < prev.end || cur.start == prev.start {
			r := errResult(fmt.Sprintf("%s contains overlapping or duplicate language-server edits at byte range %d-%d and %d-%d; nothing was written.", path, prev.start, prev.end, cur.start, cur.end))
			return nil, &r, nil
		}
	}

	after := text
	for i := len(resolved) - 1; i >= 0; i-- {
		r := resolved[i]
		after = after[:r.start] + r.edit.NewText + after[r.end:]
	}
	if after == text {
		return nil, nil, nil
	}
	validated := make([]RangeTextEdit, 0, len(resolved))
	for _, r := range resolved {
		e := r.edit
		e.ExpectedOld = r.old
		validated = append(validated, e)
	}
	return &pendingFileEdit{path: path, rangeEdits: validated, existed: true, before: raw, readOK: true, after: []byte(after), text: after}, nil, nil
}

func rangeByteOffsets(text string, e RangeTextEdit) (int, int, error) {
	if e.StartLine < 0 || e.StartCharacter < 0 || e.EndLine < 0 || e.EndCharacter < 0 {
		return 0, 0, fmt.Errorf("lines and characters must be non-negative")
	}
	if e.EndLine < e.StartLine {
		return 0, 0, fmt.Errorf("end line %d is before start line %d", e.EndLine, e.StartLine)
	}
	start, err := utf16PositionByteOffset(text, e.StartLine, e.StartCharacter)
	if err != nil {
		return 0, 0, fmt.Errorf("start: %w", err)
	}
	end, err := utf16PositionByteOffset(text, e.EndLine, e.EndCharacter)
	if err != nil {
		return 0, 0, fmt.Errorf("end: %w", err)
	}
	if end < start {
		return 0, 0, fmt.Errorf("end is before start")
	}
	return start, end, nil
}

// utf16PositionByteOffset converts an LSP position (line plus UTF-16 code-unit
// column) into a UTF-8 byte offset. Go source strings are UTF-8, while LSP
// positions are specified in UTF-16 units; counting bytes or runes here would
// put edits after non-ASCII text in the wrong place.
func utf16PositionByteOffset(text string, line, character int) (int, error) {
	pos := 0
	for l := 0; l < line; l++ {
		i := strings.IndexByte(text[pos:], '\n')
		if i < 0 {
			return 0, fmt.Errorf("line %d is beyond the end of the file", line)
		}
		pos += i + 1
	}
	units := 0
	for pos < len(text) {
		if units == character {
			return pos, nil
		}
		r, size := utf8.DecodeRuneInString(text[pos:])
		if r == '\n' || r == '\r' {
			return 0, fmt.Errorf("character %d is beyond the end of line %d", character, line+1)
		}
		if r > 0xffff {
			units += 2
		} else {
			units++
		}
		pos += size
	}
	if units == character {
		return pos, nil
	}
	return 0, fmt.Errorf("character %d is beyond the end of line %d", character, line+1)
}
