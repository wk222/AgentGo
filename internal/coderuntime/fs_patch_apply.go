package coderuntime

// Applying the hunks of one Update File section to the text of a file.

import (
	"fmt"
	"strings"
)

// rungKey is the line comparison of a match rung: 0 is exact, n is ladder[n-1].
func rungKey(rung int) func(string) string {
	if rung == 0 {
		return func(s string) string { return s }
	}
	return ladder[rung-1].key
}

// patchApplied is the outcome of applying one section's hunks.
type patchApplied struct {
	text  string
	rung  int      // loosest comparison any hunk needed; 0 when all matched exactly
	notes []string // things the model should double-check
}

// applyHunks applies hunks top to bottom: each one is searched for from where the previous one
// ended, first exactly, then through the same tolerance ladder the edit tool uses. text has LF endings.
func applyHunks(text, path string, hunks []patchHunk) (patchApplied, error) {
	trailingNL := strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}
	unit := indentUnit(lines)
	out := patchApplied{}
	cursor := 0

	for i, h := range hunks {
		if h.header != "" {
			at := findHeader(lines, cursor, h.header)
			if at < 0 {
				return out, fmt.Errorf("hunk %d of %s: the line %q after @@ was not found%s", i+1, path, h.header, afterLine(cursor))
			}
			cursor = at
		}
		pat, repl := h.old(), h.new()
		if len(pat) == 0 {
			at := len(lines)
			if h.header != "" {
				at = cursor + 1
			}
			lines = splice(lines, at, 0, repl)
			cursor = at + len(repl)
			continue
		}
		start, rung, total, ok := locateHunk(lines, pat, cursor, h.atEOF)
		if !ok {
			return out, hunkNotFound(i+1, path, lines, pat, cursor)
		}
		block := hunkBlock(h, lines[start:start+len(pat)], pat, repl, unit)
		lines = splice(lines, start, len(pat), block)
		cursor = start + len(block)
		out.rung = max(out.rung, rung)
		if total > 1 && h.header == "" {
			out.notes = append(out.notes, fmt.Sprintf("hunk %d of %s matched %d places; the first one, at line %d, was used. Add an @@ line or more context if another was meant.", i+1, path, total, start+1))
		}
	}
	if len(lines) > 0 {
		out.text = strings.Join(lines, "\n")
		if trailingNL || text == "" {
			out.text += "\n"
		}
	}
	return out, nil
}

// locateHunk finds the first place at or after from where pat occurs, using the strictest
// comparison that finds one. total counts the places found at that comparison.
func locateHunk(lines, pat []string, from int, atEOF bool) (start, rung, total int, ok bool) {
	for r := 0; r <= len(ladder); r++ {
		var hits []int
		for _, s := range findWindows(lines, pat, rungKey(r)) {
			if s >= from && (!atEOF || s+len(pat) == len(lines)) {
				hits = append(hits, s)
			}
		}
		if len(hits) > 0 {
			return hits[0], r, len(hits), true
		}
	}
	return 0, 0, 0, false
}

// hunkBlock builds what replaces the matched lines. Context lines keep the file's own text, so a
// tolerant match never rewrites a line the patch did not mean to change; added lines are
// re-indented to the style of the block they land in.
func hunkBlock(h patchHunk, actual, pat, repl []string, fileUnit string) []string {
	fitted := fitIndent(actual, pat, repl, fileUnit)
	block := make([]string, 0, len(repl))
	oldAt, newAt := 0, 0
	for _, l := range h.lines {
		switch l.op {
		case ' ':
			block = append(block, actual[oldAt])
			oldAt++
			newAt++
		case '-':
			oldAt++
		case '+':
			block = append(block, fitted[newAt])
			newAt++
		}
	}
	return block
}

func splice(lines []string, at, drop int, with []string) []string {
	out := make([]string, 0, len(lines)-drop+len(with))
	out = append(out, lines[:at]...)
	out = append(out, with...)
	return append(out, lines[at+drop:]...)
}

// findHeader returns the first line at or after from that is the @@ line: equal ignoring
// surrounding whitespace, or failing that containing it.
func findHeader(lines []string, from int, header string) int {
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == header {
			return i
		}
	}
	for i := from; i < len(lines); i++ {
		if strings.Contains(lines[i], header) {
			return i
		}
	}
	return -1
}

func afterLine(cursor int) string {
	if cursor == 0 {
		return ""
	}
	return fmt.Sprintf(" at or after line %d (hunks apply top to bottom, so list them in file order)", cursor+1)
}

func hunkNotFound(n int, path string, lines, pat []string, cursor int) error {
	var b strings.Builder
	fmt.Fprintf(&b, "hunk %d of %s: its context and removed lines were not found%s. View the file again and copy those lines exactly.", n, path, afterLine(cursor))
	if hint := closestRegion(lines, pat); hint != "" {
		b.WriteString("\n\n" + hint)
	} else if hint := firstLineHint(lines, pat); hint != "" {
		b.WriteString("\n\n" + hint)
	}
	return fmt.Errorf("%s", b.String())
}
