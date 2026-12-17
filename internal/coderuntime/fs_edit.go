package coderuntime

// edit and multiedit: exact find-and-replace on files the session has viewed.

import (
	"context"
	"fmt"
	"os"
	"strings"
)

type editArgs struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
	AllowFuzzy bool   `json:"allow_fuzzy"`
	DryRun     bool   `json:"dry_run"`
}

type multiEditOp struct {
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
	AllowFuzzy bool   `json:"allow_fuzzy"`
}

type multiEditArgs struct {
	FilePath        string        `json:"file_path"`
	Edits           []multiEditOp `json:"edits"`
	ContinueOnError bool          `json:"continue_on_error"`
	DryRun          bool          `json:"dry_run"`
}

func (t *fsTools) editTool() Tool {
	return Tool{
		Name: "edit",
		Description: "Change a file by swapping one piece of text for another. old_string must be found exactly once unless replace_all is true. " +
			"An empty old_string creates a new file from new_string; an empty new_string deletes the matched text. " +
			"Matching is exact by default. Set allow_fuzzy true only when the copied text may differ in whitespace or typographic punctuation; " +
			"the matching lines are then replaced and new_string is re-indented to fit, so check the result carefully. " +
			"Set dry_run true to see the diff this would produce without writing anything. " +
			"View the file first. For several changes to one file, use multiedit.",
		Schema: objectSchema(map[string]any{
			"file_path":   strProp("Path of the file to change"),
			"old_string":  strProp("The text to find"),
			"new_string":  strProp("The text to put in its place"),
			"replace_all": boolProp("Replace every occurrence of old_string instead of requiring exactly one (default false)"),
			"allow_fuzzy": boolProp("Allow matches that differ only in whitespace or typographic punctuation (default false)"),
			"dry_run":     boolProp("Preview the diff and write nothing (default false)"),
		}, "file_path", "old_string", "new_string"),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a editArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			return t.edit(ctx, sessionID, callID, a)
		},
	}
}

func (t *fsTools) multiEditTool() Tool {
	op := objectSchema(map[string]any{
		"old_string":  strProp("The text to find"),
		"new_string":  strProp("The text to put in its place"),
		"replace_all": boolProp("Replace every occurrence of old_string (default false)"),
		"allow_fuzzy": boolProp("Allow matches that differ only in whitespace or typographic punctuation (default false)"),
	}, "old_string", "new_string")
	return Tool{
		Name: "multiedit",
		Description: "Make several find-and-replace changes to one file in a single call. They run in the order given and each one sees the result of the one before. " +
			"By default the call is atomic: if any edit cannot be applied, nothing is written. Set continue_on_error true only when partial application is acceptable. " +
			"Only the first edit may leave old_string empty; that creates the file. " +
			"Set dry_run true to see the combined diff without writing anything. View the file first.",
		Schema: objectSchema(map[string]any{
			"file_path":         strProp("Path of the file to change"),
			"continue_on_error": boolProp("Apply later edits even when an edit fails, leaving a partial result (default false)"),
			"edits": map[string]any{
				"type": "array", "items": op,
				"description": "The changes, applied top to bottom",
			},
			"dry_run": boolProp("Preview the combined diff and write nothing (default false)"),
		}, "file_path", "edits"),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a multiEditArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			return t.multiEdit(ctx, sessionID, callID, a)
		},
	}
}

// --- loading the file for a change --------------------------------------------

// editable is a file read for modification, with LF line endings.
type editable struct {
	text string
	crlf bool
	raw  []byte
}

// loadEditable stats and reads path for a modification, after the viewed check.
func (t *fsTools) loadEditable(sessionID, path string) (*editable, *ToolResult, error) {
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		r := missingFile(path, nil)
		return nil, &r, nil
	case err != nil:
		return nil, nil, fmt.Errorf("cannot stat %s: %w", path, err)
	case info.IsDir():
		r := isDirectory(path)
		return nil, &r, nil
	}
	if r := t.verifyFresh(sessionID, path, info); r != nil {
		return nil, r, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	text, crlf := splitEOL(string(raw))
	return &editable{text: text, crlf: crlf, raw: raw}, nil, nil
}

// store writes the edited text back, restoring CRLF endings if the file had them.
// With dryRun it stops before the write and returns the preview instead.
func (t *fsTools) store(ctx context.Context, sessionID, callID, tool, path, desc string, f *editable, text string, dryRun bool) (note string, refusal *ToolResult, preview *PreviewChange, err error) {
	text = restoreLineEndings(f.text, text, string(f.raw))
	c := change{
		tool: tool, path: path, desc: desc,
		before: f.raw, existed: true, readOK: true, after: []byte(text), dryRun: dryRun,
	}
	note, refusal, err = t.persist(ctx, sessionID, callID, c)
	if err != nil || refusal != nil || !dryRun {
		return note, refusal, nil, err
	}
	p := t.previewChange(c)
	return note, nil, &p, nil
}

// createNew writes a file that must not exist yet. With dryRun it stops before
// the write and returns the preview instead.
func (t *fsTools) createNew(ctx context.Context, sessionID, callID, tool, path, content string, dryRun bool) (refusal *ToolResult, preview *PreviewChange, err error) {
	switch info, serr := os.Stat(path); {
	case serr == nil && info.IsDir():
		r := isDirectory(path)
		return &r, nil, nil
	case serr == nil:
		r := alreadyExists(path)
		return &r, nil, nil
	case !os.IsNotExist(serr):
		return nil, nil, fmt.Errorf("cannot stat %s: %w", path, serr)
	}
	c := change{tool: tool, path: path, desc: "Create file " + path, after: []byte(content), dryRun: dryRun}
	_, refusal, err = t.persist(ctx, sessionID, callID, c)
	if err != nil || refusal != nil || !dryRun {
		return refusal, nil, err
	}
	p := t.previewChange(c)
	return nil, &p, nil
}

// --- edit ----------------------------------------------------------------------

func (t *fsTools) edit(ctx context.Context, sessionID, callID string, a editArgs) (ToolResult, error) {
	if a.FilePath == "" {
		return needFilePath(), nil
	}
	path := t.resolve(a.FilePath)

	res, err := t.withPathLock(ctx, path, func() (ToolResult, error) {
		if a.OldString == "" {
			refusal, preview, err := t.createNew(ctx, sessionID, callID, "edit", path, a.NewString, a.DryRun)
			if refusal != nil || err != nil {
				if refusal != nil {
					return *refusal, nil
				}
				return ToolResult{}, err
			}
			if preview != nil {
				return dryRunResult(*preview), nil
			}
			return okResult("Created " + path), nil
		}
		return t.replaceText(ctx, sessionID, callID, path, a)
	})
	if err != nil || res.IsError {
		return res, err
	}
	if a.DryRun {
		return res, nil // nothing changed, so no diagnostics to append
	}
	return okResult(withDiagnostics(res.Content, t.afterChange(ctx, sessionID, callID, path))), nil
}

func (t *fsTools) replaceText(ctx context.Context, sessionID, callID, path string, a editArgs) (ToolResult, error) {
	f, refusal, err := t.loadEditable(sessionID, path)
	if refusal != nil || err != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	got, aerr := applyEdit(f.text, a.OldString, a.NewString, a.ReplaceAll, a.AllowFuzzy)
	if aerr != nil {
		return errResult(aerr.Error()), nil
	}
	if got.Content == f.text {
		return noChange(path), nil
	}

	desc, msg := "Edit file "+path, fmt.Sprintf("Edited %s: replaced %s.", path, plural(got.Count, "occurrence", "occurrences"))
	if a.NewString == "" {
		desc, msg = "Delete text from file "+path, fmt.Sprintf("Edited %s: removed %s.", path, plural(got.Count, "occurrence", "occurrences"))
	}
	note, refusal, preview, err := t.store(ctx, sessionID, callID, "edit", path, desc, f, got.Content, a.DryRun)
	if refusal != nil || err != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	if preview != nil {
		return okResult(preview.Message), nil
	}
	return okResult(withEditNotes(msg, got.Rung, got.Stripped) + note), nil
}

// --- multiedit -------------------------------------------------------------------

func (t *fsTools) multiEdit(ctx context.Context, sessionID, callID string, a multiEditArgs) (ToolResult, error) {
	if a.FilePath == "" {
		return needFilePath(), nil
	}
	if len(a.Edits) == 0 {
		return errResult("edits is empty; give at least one change."), nil
	}
	for i, e := range a.Edits[1:] {
		if e.OldString == "" {
			return errResult(fmt.Sprintf("edit %d has an empty old_string; only the first edit may, to create the file.", i+2)), nil
		}
	}
	path := t.resolve(a.FilePath)

	res, err := t.withPathLock(ctx, path, func() (ToolResult, error) {
		if a.Edits[0].OldString == "" {
			return t.multiCreate(ctx, sessionID, callID, path, a.Edits, a.ContinueOnError, a.DryRun)
		}
		return t.multiModify(ctx, sessionID, callID, path, a.Edits, a.ContinueOnError, a.DryRun)
	})
	if err != nil || res.IsError {
		return res, err
	}
	if a.DryRun {
		return res, nil // nothing changed, so no diagnostics to append
	}
	return okResult(withDiagnostics(res.Content, t.afterChange(ctx, sessionID, callID, path))), nil
}

type editFailure struct {
	n   int // 1-based position in the request
	why string
}

// runEdits applies ops in order to text. A failing op is recorded and skipped.
// first is the position number of ops[0]; rung is the loosest comparison any op
// needed (0 when every op matched literally).
func runEdits(text string, ops []multiEditOp, first int, continueOnError bool) (out string, failed []editFailure, rung int, stripped bool) {
	out = text
	for i, op := range ops {
		if op.OldString == "" && op.NewString == "" {
			continue
		}
		got, err := applyEdit(out, op.OldString, op.NewString, op.ReplaceAll, op.AllowFuzzy)
		if err != nil {
			failed = append(failed, editFailure{n: first + i, why: err.Error()})
			if !continueOnError {
				return text, failed, rung, stripped
			}
			continue
		}
		rung = max(rung, got.Rung)
		stripped = stripped || got.Stripped
		out = got.Content
	}
	return out, failed, rung, stripped
}

func appendFailures(r ToolResult, failed []editFailure) ToolResult {
	var b strings.Builder
	b.WriteString(r.Content)
	for _, f := range failed {
		fmt.Fprintf(&b, "\n  edit %d not applied: %s", f.n, f.why)
	}
	r.Content = b.String()
	return r
}

func (t *fsTools) multiCreate(ctx context.Context, sessionID, callID, path string, ops []multiEditOp, continueOnError, dryRun bool) (ToolResult, error) {
	// The first op's new_string is the seed; the rest edit it.
	text, failed, rung, stripped := runEdits(ops[0].NewString, ops[1:], 2, continueOnError)
	if len(failed) > 0 && !continueOnError {
		return appendFailures(errResult(fmt.Sprintf("edit %d failed; %s was not created.", failed[0].n, path)), failed), nil
	}
	refusal, preview, err := t.createNew(ctx, sessionID, callID, "multiedit", path, text, dryRun)
	if refusal != nil || err != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	if preview != nil {
		return dryRunResult(*preview), nil
	}
	msg := fmt.Sprintf("Created %s from %d edits.", path, len(ops))
	if len(failed) > 0 {
		msg = fmt.Sprintf("Created %s: %d of %d edits applied.", path, len(ops)-len(failed), len(ops))
	}
	return appendFailures(okResult(withEditNotes(msg, rung, stripped)), failed), nil
}

func (t *fsTools) multiModify(ctx context.Context, sessionID, callID, path string, ops []multiEditOp, continueOnError, dryRun bool) (ToolResult, error) {
	f, refusal, err := t.loadEditable(sessionID, path)
	if refusal != nil || err != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	text, failed, rung, stripped := runEdits(f.text, ops, 1, continueOnError)
	if len(failed) > 0 && !continueOnError {
		return appendFailures(errResult(fmt.Sprintf("edit %d failed; %s is unchanged.", failed[0].n, path)), failed), nil
	}
	if text == f.text {
		if len(failed) > 0 {
			return appendFailures(errResult(fmt.Sprintf("None of the %d edits could be applied; %s is unchanged.", len(ops), path)), failed), nil
		}
		return noChange(path), nil
	}

	applied := len(ops) - len(failed)
	desc := fmt.Sprintf("Apply %d edits to file %s", applied, path)
	msg := fmt.Sprintf("Edited %s: all %d edits applied.", path, len(ops))
	if len(failed) > 0 {
		desc = fmt.Sprintf("Apply %d of %d edits to file %s", applied, len(ops), path)
		msg = fmt.Sprintf("Edited %s: %d of %d edits applied.", path, applied, len(ops))
	}
	note, refusal, preview, err := t.store(ctx, sessionID, callID, "multiedit", path, desc, f, text, dryRun)
	if refusal != nil || err != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	if preview != nil {
		return appendFailures(okResult(preview.Message), failed), nil
	}
	return appendFailures(okResult(withEditNotes(msg, rung, stripped)+note), failed), nil
}
