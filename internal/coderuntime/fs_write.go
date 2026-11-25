package coderuntime

// write: create a file or replace one wholesale.

import (
	"context"
	"fmt"
	"os"
)

type writeArgs struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
	DryRun   bool   `json:"dry_run"`
}

func (t *fsTools) writeTool() Tool {
	return Tool{
		Name: "write",
		Description: "Create a file with exactly `content`, or replace an existing file's whole contents; missing parent folders are created. " +
			"Replacing a file requires that you viewed it in this session and that it has not changed since. " +
			"To alter part of a file, use edit or multiedit instead; keep write for new files and complete rewrites. " +
			"Set dry_run true to see the diff this would produce without writing anything (useful before a large rewrite).",
		Schema: objectSchema(map[string]any{
			"file_path": strProp("Path of the file to create or replace"),
			"content":   strProp("The full text the file should contain"),
			"dry_run":   boolProp("Preview the diff and write nothing (default false)"),
		}, "file_path", "content"),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a writeArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			return t.write(ctx, sessionID, callID, a)
		},
	}
}

func (t *fsTools) write(ctx context.Context, sessionID, callID string, a writeArgs) (ToolResult, error) {
	if a.FilePath == "" {
		return needFilePath(), nil
	}
	path := t.resolve(a.FilePath)

	// The lock covers the checks and the write, not the diagnostics afterwards,
	// so queued writes to one file do not wait on a language server.
	res, err := t.withPathLock(ctx, path, func() (ToolResult, error) {
		return t.replaceWhole(ctx, sessionID, callID, path, a.Content, a.DryRun)
	})
	if err != nil || res.IsError {
		return res, err
	}
	if a.DryRun {
		return res, nil // nothing changed, so no diagnostics to append
	}
	return okResult(withDiagnostics(res.Content, t.afterChange(ctx, sessionID, callID, path))), nil
}

// replaceWhole performs the checks and the write; on success the result holds
// the confirmation line. With dryRun set it stops before the write and returns
// the preview instead.
func (t *fsTools) replaceWhole(ctx context.Context, sessionID, callID, path, content string, dryRun bool) (ToolResult, error) {
	c := change{tool: "write", path: path, after: []byte(content), desc: "Create file " + path, dryRun: dryRun}

	info, err := os.Stat(path)
	switch {
	case err == nil:
		if info.IsDir() {
			return isDirectory(path), nil
		}
		if r := t.verifyFresh(sessionID, path, info); r != nil {
			return *r, nil
		}
		c.existed = true
		c.desc = "Overwrite file " + path
		if prev, rerr := os.ReadFile(path); rerr == nil {
			c.before, c.readOK = prev, true
			if string(prev) == content && !dryRun {
				return errResult(path + " already holds exactly this content; nothing written."), nil
			}
		}
	case !os.IsNotExist(err):
		return ToolResult{}, fmt.Errorf("cannot stat %s: %w", path, err)
	}

	if dryRun {
		// Run the same checks a real write would (secret guard, approval), then stop.
		if _, refusal, err := t.persist(ctx, sessionID, callID, c); err != nil || refusal != nil {
			if refusal != nil {
				return *refusal, nil
			}
			return ToolResult{}, err
		}
		return dryRunResult(t.previewChange(c)), nil
	}

	note, refusal, err := t.persist(ctx, sessionID, callID, c)
	if err != nil || refusal != nil {
		if refusal != nil {
			return *refusal, nil
		}
		return ToolResult{}, err
	}
	verb := "Created"
	if c.existed {
		verb = "Replaced"
	}
	return okResult(fmt.Sprintf("%s %s (%d bytes)%s", verb, path, len(content), note)), nil
}
