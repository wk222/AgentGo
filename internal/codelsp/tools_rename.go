package codelsp

// lsp_rename turns a language-server workspace edit into a reviewed file
// transaction. It is deliberately conservative: resource operations, snippet
// edits and ancillary rewrites are rejected rather than partially understood.

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/charmbracelet/x/powernap/pkg/lsp/protocol"

	"agentgo/internal/coderuntime"
)

type renameArgs struct {
	Symbol  string `json:"symbol"`
	NewName string `json:"new_name"`
	Path    string `json:"path"`
	DryRun  *bool  `json:"dry_run"`
}

func (ts *toolset) renameTool() coderuntime.Tool {
	return coderuntime.Tool{
		Name:        "lsp_rename",
		Description: "Rename a symbol through the language server as one atomic multi-file transaction. Default is a dry-run combined diff; set dry_run false only after review. Unsafe or non-text workspace edits are rejected.",
		Schema: schemaOf(map[string]any{
			"symbol":   textProp("Current name of the function, type, variable or other symbol"),
			"new_name": textProp("Replacement identifier"),
			"path":     pathProp(),
			"dry_run":  map[string]any{"type": "boolean", "description": "Preview without writing (default true)"},
		}, "symbol", "new_name"),
		Run: func(ctx context.Context, sessionID, callID, args string) (coderuntime.ToolResult, error) {
			var a renameArgs
			if r, bad := bind(args, &a); bad {
				return r, nil
			}
			return ts.rename(ctx, sessionID, callID, a)
		},
	}
}

func (ts *toolset) rename(ctx context.Context, sessionID, callID string, a renameArgs) (coderuntime.ToolResult, error) {
	if a.Symbol == "" {
		return refuse("symbol is required."), nil
	}
	if a.NewName == "" {
		return refuse("new_name is required."), nil
	}
	if a.NewName == a.Symbol {
		return refuse("new_name is the same as symbol; there is nothing to rename."), nil
	}
	if ts.applyRangeEdits == nil {
		return refuse("lsp_rename is not connected to the file-edit transaction machinery in this build."), nil
	}
	st, err := ts.bestSite(ctx, a.Symbol, ts.searchFrom(a.Path))
	if err != nil {
		return refuse(explainLookup(err, a.Symbol)), nil
	}
	edit, err := st.sess.rename(ctx, st.path, st.line, st.col, a.NewName)
	if err != nil {
		return refuse(fmt.Sprintf("The language server could not rename %q: %v", a.Symbol, err)), nil
	}
	bare := a.Symbol[nameOffset(a.Symbol):]
	files, err := workspaceEditFiles(edit, bare)
	if err != nil {
		return refuse("The language-server rename was not safe to apply: " + err.Error()), nil
	}
	if len(files) == 0 {
		return reply(fmt.Sprintf("The language server returned no edits for renaming %q to %q.", a.Symbol, a.NewName)), nil
	}
	dryRun := true
	if a.DryRun != nil {
		dryRun = *a.DryRun
	}
	desc := fmt.Sprintf("Rename %q to %q through LSP across %s", a.Symbol, a.NewName, plural(len(files), "file", "files"))
	res, err := ts.applyRangeEdits(ctx, sessionID, callID, files, dryRun, "lsp_rename", desc)
	if err != nil {
		return coderuntime.ToolResult{}, err
	}
	return res, nil
}

func workspaceEditFiles(edit *protocol.WorkspaceEdit, expectedOld string) ([]coderuntime.FileRangeEdits, error) {
	if edit == nil {
		return nil, nil
	}
	byFile := map[string][]coderuntime.RangeTextEdit{}
	add := func(uri protocol.DocumentURI, te protocol.TextEdit) error {
		path, err := uri.Path()
		if err != nil {
			return fmt.Errorf("edit URI %q is not a file path: %w", uri, err)
		}
		if path == "" {
			return fmt.Errorf("edit URI %q is empty", uri)
		}
		path = filepath.Clean(path)
		byFile[path] = append(byFile[path], coderuntime.RangeTextEdit{
			StartLine:      int(te.Range.Start.Line),
			StartCharacter: int(te.Range.Start.Character),
			EndLine:        int(te.Range.End.Line),
			EndCharacter:   int(te.Range.End.Character),
			NewText:        te.NewText,
			ExpectedOld:    expectedOld,
		})
		return nil
	}

	// documentChanges is preferred when present because this client advertises
	// support for it. Resource operations are rejected: moving or deleting files
	// is outside the safe text-rename transaction this tool implements.
	if len(edit.DocumentChanges) > 0 {
		for _, dc := range edit.DocumentChanges {
			if dc.TextDocumentEdit == nil {
				return nil, fmt.Errorf("it includes a create/rename/delete resource operation, which this text-only rename does not apply")
			}
			for _, wrapped := range dc.TextDocumentEdit.Edits {
				te, err := wrapped.AsTextEdit()
				if err != nil {
					return nil, fmt.Errorf("it includes an annotated or snippet edit that cannot be validated as plain text: %w", err)
				}
				if err := add(dc.TextDocumentEdit.TextDocument.URI, te); err != nil {
					return nil, err
				}
			}
		}
	} else {
		for uri, edits := range edit.Changes {
			for _, te := range edits {
				if err := add(uri, te); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(byFile) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(byFile))
	for p := range byFile {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]coderuntime.FileRangeEdits, 0, len(paths))
	for _, p := range paths {
		edits := byFile[p]
		for _, e := range edits {
			if e.NewText == "" {
				return nil, fmt.Errorf("it deletes text in %s instead of performing a pure rename", p)
			}
		}
		out = append(out, coderuntime.FileRangeEdits{FilePath: p, Edits: edits})
	}
	return out, nil
}
