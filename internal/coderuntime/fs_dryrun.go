package coderuntime

// dry_run: show what a write/edit/multiedit call would change, without writing.
//
// Why this exists: the per-call approval prompt is the wrong place to judge an
// edit. By the time the card appears the model has already decided what to write,
// and "edit file src/a.go" says nothing about whether the edit is right. A preview
// turns the same information into something reviewable — the actual lines that
// would appear and disappear — and it costs nothing on disk.
//
// It is also what makes a relaxed approval policy safe: when an edit inside the
// workspace no longer asks per call (governance/turn_net.go), the person can still
// ask for the diff before it lands.

import (
	"fmt"
	"strings"
)

// previewChange renders the preview for one pending change. old/new labels follow
// git's convention for a file that does not exist yet (/dev/null).
func (t *fsTools) previewChange(c change) PreviewChange {
	oldText, newText := string(c.before), string(c.after)
	oldName, newName := c.path, c.path
	if !c.existed {
		oldText = ""
		oldName = "/dev/null"
	}
	body, added, removed := unifiedDiff(oldName, newName, oldText, newText, 3)

	p := PreviewChange{
		Path:    c.path,
		Existed: c.existed,
		Added:   added,
		Removed: removed,
		Diff:    body,
	}
	verb := "create"
	if c.existed {
		verb = "rewrite"
	}
	if body == "" && added == 0 && removed == 0 {
		p.Message = fmt.Sprintf("Dry run: %s %s would change nothing; the file already holds exactly this content.", verb, c.path)
		return p
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Dry run: would %s %s (+%d -%d). Nothing was written.\n",
		verb, c.path, added, removed)
	if body != "" {
		b.WriteString(body)
	}
	b.WriteString("\nCall again with dry_run false (or omit it) to apply this change.")
	p.Message = b.String()
	return p
}

// dryRunResult wraps a preview as the tool result the model sees. It is a success,
// not an error: a preview that was refused by the secret guard or by approval never
// reaches here.
func dryRunResult(p PreviewChange) ToolResult {
	return okResult(p.Message)
}
