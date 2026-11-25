package coderuntime

// A small unified-diff renderer for the dry-run preview.
//
// It exists because a dry run has to show the person what WOULD change before
// anything is written: "I will replace 3 lines in src/a.go" is not reviewable,
// the actual lines are. The repository already has diff-shaped things, but all of
// them go through git (workspace diff, IDE diff) and a dry run must work without a
// repository, without a commit, and on a file that does not exist yet.
//
// Line-level longest-common-subsequence is enough here. The inputs are one file's
// old and new text, the caller caps how much it renders, and a per-character diff
// would only make the output harder to read.

import (
	"fmt"
	"strings"
)

// diffLimits caps what one preview renders, so a whole-file rewrite of a large
// file cannot flood the model's context or the approval card.
const (
	diffMaxLines = 400 // per side, before giving up and saying so
	diffMaxBytes = 64 * 1024
)

// unifiedDiff renders old→new as a unified diff with n lines of context.
// oldName and newName are the labels after --- and +++.
//
// It returns ("", stats) when the texts are equal. The stats line is always
// populated, so a caller can say how much changed even when the body is capped.
func unifiedDiff(oldName, newName, oldText, newText string, context int) (body string, added, removed int) {
	if oldText == newText {
		return "", 0, 0
	}
	if context < 0 {
		context = 3
	}
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)

	// Too large to diff line by line within the budget: report the counts only.
	if len(oldLines) > diffMaxLines || len(newLines) > diffMaxLines ||
		len(oldText) > diffMaxBytes || len(newText) > diffMaxBytes {
		a, r := roughLineDelta(oldLines, newLines)
		return fmt.Sprintf("(diff omitted: the file has %d lines and the preview is capped at %d)\n",
			max(len(oldLines), len(newLines)), diffMaxLines), a, r
	}

	ops := diffOps(oldLines, newLines)
	for _, op := range ops {
		switch op.kind {
		case opAdd:
			added++
		case opDel:
			removed++
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldName, newName)
	for _, h := range diffHunks(ops, len(oldLines), len(newLines), context) {
		b.WriteString(h)
	}
	return b.String(), added, removed
}

// splitDiffLines keeps a trailing newline from inventing an empty last line, and
// drops a CRLF file's carriage returns: the diff is rendered for a reader (a
// terminal, a chat card), where a stray \r would move the cursor to the start of
// the line and erase part of it.
func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

func roughLineDelta(oldLines, newLines []string) (added, removed int) {
	// Without an LCS, use the length difference as a lower bound and call the
	// shared prefix/suffix equal, which is what a reader would assume.
	n := min(len(oldLines), len(newLines))
	same := 0
	for i := 0; i < n; i++ {
		if oldLines[i] == newLines[i] {
			same++
		}
	}
	removed = len(oldLines) - same
	added = len(newLines) - same
	return added, removed
}

type diffOpKind int

const (
	opKeep diffOpKind = iota
	opAdd
	opDel
)

type diffOp struct {
	kind diffOpKind
	text string
}

// diffOps is a plain LCS over lines. Memory is O(len(a)*len(b)) which the
// diffMaxLines cap keeps at 400*400 ints at worst.
func diffOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	// lcs[i][j] = length of the longest common subsequence of a[i:], b[j:].
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	ops := make([]diffOp, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{opKeep, a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, diffOp{opDel, a[i]})
			i++
		default:
			ops = append(ops, diffOp{opAdd, b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{opDel, a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{opAdd, b[j]})
	}
	return ops
}

// diffHunks turns ops into unified hunks, keeping context lines around changes.
func diffHunks(ops []diffOp, oldLen, newLen, context int) []string {
	var changed []int
	for i, op := range ops {
		if op.kind != opKeep {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return nil
	}

	// Line numbers are tracked per side as we walk, so each hunk can print its
	// own @@ header without a second pass.
	oldAt, newAt := make([]int, len(ops)+1), make([]int, len(ops)+1)
	o, n := 1, 1
	for i, op := range ops {
		oldAt[i], newAt[i] = o, n
		switch op.kind {
		case opKeep:
			o++
			n++
		case opDel:
			o++
		case opAdd:
			n++
		}
	}
	oldAt[len(ops)], newAt[len(ops)] = o, n

	var out []string
	for k := 0; k < len(changed); {
		start := max(0, changed[k]-context)
		end := changed[k]
		// Extend while the next change is close enough to share one hunk.
		for k < len(changed)-1 && changed[k+1]-end <= 2*context {
			k++
			end = changed[k]
		}
		end = min(len(ops), end+context+1)
		k++

		oldCount, newCount := 0, 0
		for _, op := range ops[start:end] {
			switch op.kind {
			case opKeep:
				oldCount++
				newCount++
			case opDel:
				oldCount++
			case opAdd:
				newCount++
			}
		}
		var h strings.Builder
		fmt.Fprintf(&h, "@@ -%d,%d +%d,%d @@\n", oldAt[start], oldCount, newAt[start], newCount)
		for _, op := range ops[start:end] {
			switch op.kind {
			case opKeep:
				h.WriteString(" " + op.text + "\n")
			case opDel:
				h.WriteString("-" + op.text + "\n")
			case opAdd:
				h.WriteString("+" + op.text + "\n")
			}
		}
		out = append(out, h.String())
	}
	return out
}
