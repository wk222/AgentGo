package coderuntime

// multi_file_edit: one reviewed transaction across several files.
//
// The single-file edit tools are deliberately small, but refactors rarely touch
// one file. This tool validates every file against the bytes that are really on
// disk before asking approval once. Writes are then applied together; if the
// filesystem itself fails part-way, earlier files are restored and files created
// by the transaction are removed, so a rejected or broken transaction does not
// leave the repository in a half-renamed state.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type multiFileEditFile struct {
	FilePath string        `json:"file_path"`
	Edits    []multiEditOp `json:"edits"`
}

type multiFileEditArgs struct {
	Files  []multiFileEditFile `json:"files"`
	DryRun bool                `json:"dry_run"`
}

type pendingFileEdit struct {
	path       string
	ops        []multiEditOp
	rangeEdits []RangeTextEdit
	existed    bool
	deleted    bool // the file is removed, not written
	before     []byte
	after      []byte
	readOK     bool
	text       string
	rung       int
}

func (t *fsTools) multiFileEditTool() Tool {
	op := objectSchema(map[string]any{
		"old_string":  strProp("The text to find"),
		"new_string":  strProp("The text to put in its place"),
		"replace_all": boolProp("Replace every occurrence of old_string (default false)"),
		"allow_fuzzy": boolProp("Allow matches that differ only in whitespace or typographic punctuation (default false)"),
	}, "old_string", "new_string")
	fileSchema := objectSchema(map[string]any{
		"file_path": strProp("Path of one file to change"),
		"edits": map[string]any{
			"type": "array", "items": op,
			"description": "The changes for this file, applied top to bottom",
		},
	}, "file_path", "edits")
	return Tool{
		Name:        "multi_file_edit",
		Description: "Atomically edit several files in one reviewed transaction. All files are validated first; any failure writes nothing. Uses multiedit semantics per file. Use dry_run for the combined diff. View existing files first.",
		Schema: objectSchema(map[string]any{
			"files": map[string]any{
				"type": "array", "items": fileSchema,
				"description": "Files and edits",
			},
			"dry_run": boolProp("Preview the combined diff and write nothing (default false)"),
		}, "files"),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a multiFileEditArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			return t.multiFileEdit(ctx, sessionID, callID, a)
		},
	}
}

func (t *fsTools) multiFileEdit(ctx context.Context, sessionID, callID string, a multiFileEditArgs) (ToolResult, error) {
	if len(a.Files) == 0 {
		return errResult("files is empty; give at least one file to change."), nil
	}
	paths := make([]string, 0, len(a.Files))
	seenPath := map[string]bool{}
	for i, f := range a.Files {
		if f.FilePath == "" {
			return errResult(fmt.Sprintf("files[%d].file_path is required.", i)), nil
		}
		if len(f.Edits) == 0 {
			return errResult(fmt.Sprintf("%s has no edits; remove the file or give at least one change.", f.FilePath)), nil
		}
		for j, e := range f.Edits[1:] {
			if e.OldString == "" {
				return errResult(fmt.Sprintf("%s edit %d has an empty old_string; only the first edit may, to create the file.", f.FilePath, j+2)), nil
			}
		}
		p := t.resolve(f.FilePath)
		key := lockKey(p)
		if seenPath[key] {
			return errResult(p + " occurs more than once in the transaction; combine its edits into one entry."), nil
		}
		seenPath[key] = true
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

	pending := make([]*pendingFileEdit, 0, len(a.Files))
	for _, f := range a.Files {
		p, refusal, err := t.prepareFileEdit(sessionID, f)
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
		return errResult("The transaction would change nothing; every file already holds the requested content."), nil
	}

	desc := fmt.Sprintf("Apply one edit transaction to %s", plural(len(pending), "file", "files"))
	done := fmt.Sprintf("Edited %s in one transaction: %s.", plural(len(pending), "file", "files"), multiFileNames(pending))
	return t.commitPending(ctx, sessionID, callID, "multi_file_edit", desc, done, pending, a.DryRun)
}

// commitPending is the shared end of the multi-file tools: every file is checked, one approval
// covers them all, the writes are applied together, and a failure part-way restores the earlier
// ones. done is the confirmation returned after a real write.
func (t *fsTools) commitPending(ctx context.Context, sessionID, callID, tool, desc, done string, pending []*pendingFileEdit, dryRun bool) (ToolResult, error) {
	for _, p := range pending {
		if r := t.guardContent(p.path, string(p.before), string(p.after)); r != nil {
			return *r, nil
		}
	}

	req := FSRequest{SessionID: sessionID, CallID: callID, Tool: tool, Action: "write", Path: pending[0].path, Description: desc, DryRun: dryRun}
	if !t.approve(ctx, req) {
		return errResult(refusedByUser), nil
	}
	if dryRun {
		return okResult(multiFilePreview(pending)), nil
	}

	written := make([]*pendingFileEdit, 0, len(pending))
	rollback := func() {
		for i := len(written) - 1; i >= 0; i-- {
			p := written[i]
			if p.existed {
				_ = os.WriteFile(p.path, p.before, 0o644)
			} else {
				_ = os.Remove(p.path)
			}
		}
	}
	for _, p := range pending {
		if p.existed {
			info, err := os.Stat(p.path)
			if err != nil {
				rollback()
				return errResult(fmt.Sprintf("Transaction aborted before writing %s: cannot stat it (%v). Earlier writes were rolled back.", p.path, err)), nil
			}
			if r := t.verifyFresh(sessionID, p.path, info); r != nil {
				rollback()
				return errResult("Transaction aborted before writing " + p.path + ": it changed after validation. Earlier writes were rolled back.\n" + r.Content), nil
			}
		}
		if p.deleted {
			t.backupBeforeOverwrite(p.path)
			if err := os.Remove(p.path); err != nil {
				rollback()
				return errResult(fmt.Sprintf("Transaction aborted while deleting %s: %v. Earlier writes were rolled back.", p.path, err)), nil
			}
			written = append(written, p)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
			rollback()
			return errResult(fmt.Sprintf("Transaction aborted before writing %s: cannot create its parent folders (%v). Earlier writes were rolled back.", p.path, err)), nil
		}
		if p.existed {
			t.backupBeforeOverwrite(p.path)
		}
		if err := os.WriteFile(p.path, p.after, 0o644); err != nil {
			rollback()
			return errResult(fmt.Sprintf("Transaction aborted while writing %s: %v. Earlier writes were rolled back.", p.path, err)), nil
		}
		written = append(written, p)
	}
	for _, p := range pending {
		c := change{tool: tool, path: p.path, desc: desc, before: p.before, existed: p.existed, readOK: p.readOK, after: p.after}
		t.record(ctx, sessionID, callID, c)
		t.markViewed(sessionID, p.path)
	}
	return okResult(done), nil
}

func (t *fsTools) prepareFileEdit(sessionID string, f multiFileEditFile) (*pendingFileEdit, *ToolResult, error) {
	path := t.resolve(f.FilePath)
	if f.Edits[0].OldString == "" {
		switch info, err := os.Stat(path); {
		case err == nil && info.IsDir():
			r := isDirectory(path)
			return nil, &r, nil
		case err == nil:
			r := alreadyExists(path)
			return nil, &r, nil
		case !os.IsNotExist(err):
			return nil, nil, fmt.Errorf("cannot stat %s: %w", path, err)
		}
		text, failed, rung, _ := runEdits(f.Edits[0].NewString, f.Edits[1:], 2, false)
		if len(failed) > 0 {
			r := appendFailures(errResult(fmt.Sprintf("%s edit %d failed; the transaction was not applied.", path, failed[0].n)), failed)
			return nil, &r, nil
		}
		return &pendingFileEdit{path: path, ops: f.Edits, after: []byte(text), text: text, rung: rung}, nil, nil
	}

	e, refusal, err := t.loadEditable(sessionID, path)
	if refusal != nil || err != nil {
		return nil, refusal, err
	}
	text, failed, rung, _ := runEdits(e.text, f.Edits, 1, false)
	if len(failed) > 0 {
		r := appendFailures(errResult(fmt.Sprintf("%s edit %d failed; the transaction was not applied.", path, failed[0].n)), failed)
		return nil, &r, nil
	}
	if text == e.text {
		return nil, nil, nil
	}
	text = restoreLineEndings(e.text, text, string(e.raw))
	return &pendingFileEdit{path: path, ops: f.Edits, existed: true, before: e.raw, readOK: true, after: []byte(text), text: text, rung: rung}, nil, nil
}

func multiFileNames(files []*pendingFileEdit) string {
	names := make([]string, 0, len(files))
	for _, p := range files {
		names = append(names, p.path)
	}
	return strings.Join(names, ", ")
}

func multiFilePreview(files []*pendingFileEdit) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Dry run: one transaction would change %s. Nothing was written.\n", plural(len(files), "file", "files"))
	totalAdd, totalDel := 0, 0
	for _, p := range files {
		oldText, newText := string(p.before), string(p.after)
		oldName, newName := p.path, p.path
		if !p.existed {
			oldText = ""
			oldName = "/dev/null"
		}
		if p.deleted {
			newText = ""
			newName = "/dev/null"
		}
		diff, added, removed := unifiedDiff(oldName, newName, oldText, newText, 3)
		totalAdd += added
		totalDel += removed
		if diff != "" {
			b.WriteString("\n")
			b.WriteString(diff)
		}
	}
	fmt.Fprintf(&b, "\nTotal: +%d -%d across %s.\nCall again with dry_run false (or omit it) to apply the whole transaction atomically.", totalAdd, totalDel, plural(len(files), "file", "files"))
	return b.String()
}
