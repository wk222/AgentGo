package codelsp

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/powernap/pkg/lsp/protocol"

	"agentgo/internal/coderuntime"
)

func TestWorkspaceEditFilesConvertsPlainTextEdits(t *testing.T) {
	uri := protocol.URIFromPath("main.go")
	edit := &protocol.WorkspaceEdit{Changes: map[protocol.DocumentURI][]protocol.TextEdit{
		uri: {{
			Range:   protocol.Range{Start: protocol.Position{Line: 1, Character: 5}, End: protocol.Position{Line: 1, Character: 12}},
			NewText: "NewName",
		}},
	}}
	files, err := workspaceEditFiles(edit, "OldName")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || len(files[0].Edits) != 1 {
		t.Fatalf("unexpected files: %#v", files)
	}
	e := files[0].Edits[0]
	if e.ExpectedOld != "OldName" || e.NewText != "NewName" || e.StartLine != 1 || e.StartCharacter != 5 || e.EndCharacter != 12 {
		t.Fatalf("unexpected edit: %#v", e)
	}
}

func TestWorkspaceEditFilesRejectsResourceOperations(t *testing.T) {
	edit := &protocol.WorkspaceEdit{DocumentChanges: []protocol.DocumentChange{{CreateFile: &protocol.CreateFile{URI: "file:///tmp/new.go"}}}}
	if _, err := workspaceEditFiles(edit, "OldName"); err == nil || !strings.Contains(err.Error(), "resource operation") {
		t.Fatalf("resource operation not rejected: %v", err)
	}
}

func TestWorkspaceEditFilesRejectsDeleteOnlyEdit(t *testing.T) {
	uri := protocol.URIFromPath("main.go")
	edit := &protocol.WorkspaceEdit{Changes: map[protocol.DocumentURI][]protocol.TextEdit{
		uri: {{Range: protocol.Range{}, NewText: ""}},
	}}
	if _, err := workspaceEditFiles(edit, "OldName"); err == nil || !strings.Contains(err.Error(), "deletes text") {
		t.Fatalf("delete edit not rejected: %v", err)
	}
}

var _ coderuntime.FileRangeEdits
