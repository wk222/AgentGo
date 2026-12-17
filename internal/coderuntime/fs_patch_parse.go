package coderuntime

// The text format of apply_patch.
//
//	*** Begin Patch
//	*** Add File: path          every following line starts with +
//	*** Delete File: path
//	*** Update File: path
//	*** Move to: new/path       optional, right after Update File
//	@@ optional line that locates the hunk
//	 context line               one leading space
//	-removed line
//	+added line
//	*** End of File             optional, pins the hunk to the end of the file
//	*** End Patch
//
// Hunks are located by their context and removed lines, not by line numbers.

import (
	"fmt"
	"strings"
)

type patchKind int

const (
	patchAdd patchKind = iota
	patchUpdate
	patchDelete
)

type patchLine struct {
	op   byte // ' ', '-' or '+'
	text string
}

type patchHunk struct {
	header string // text after @@, the line to find before the hunk
	lines  []patchLine
	atEOF  bool
}

type patchSection struct {
	kind   patchKind
	path   string
	moveTo string
	added  []string // Add File: the new file's lines
	hunks  []patchHunk
	at     int // 1-based line of the section header, for messages
}

const (
	patchBegin    = "*** Begin Patch"
	patchEnd      = "*** End Patch"
	patchAddFile  = "*** Add File: "
	patchDelFile  = "*** Delete File: "
	patchUpdFile  = "*** Update File: "
	patchMoveTo   = "*** Move to: "
	patchEndOfFil = "*** End of File"
)

// old returns the lines a hunk expects to find: context and removed lines.
func (h patchHunk) old() []string { return h.pick('-') }

// new returns the lines a hunk leaves behind: context and added lines.
func (h patchHunk) new() []string { return h.pick('+') }

func (h patchHunk) pick(drop byte) []string {
	var out []string
	for _, l := range h.lines {
		if l.op == ' ' || l.op == drop {
			out = append(out, l.text)
		}
	}
	return out
}

func parsePatch(text string) ([]patchSection, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != patchBegin {
		return nil, fmt.Errorf("the patch must start with %q", patchBegin)
	}
	if strings.TrimSpace(lines[len(lines)-1]) != patchEnd {
		return nil, fmt.Errorf("the patch must end with %q", patchEnd)
	}
	body := lines[1 : len(lines)-1]

	var secs []patchSection
	var cur *patchSection
	var hunk *patchHunk
	closeHunk := func() {
		if cur != nil && hunk != nil {
			cur.hunks = append(cur.hunks, *hunk)
		}
		hunk = nil
	}
	closeSection := func() error {
		closeHunk()
		if cur == nil {
			return nil
		}
		if err := cur.check(); err != nil {
			return err
		}
		secs = append(secs, *cur)
		cur = nil
		return nil
	}

	for i, raw := range body {
		n := i + 2 // 1-based line in the patch
		switch {
		case strings.HasPrefix(raw, patchAddFile), strings.HasPrefix(raw, patchDelFile), strings.HasPrefix(raw, patchUpdFile):
			if err := closeSection(); err != nil {
				return nil, err
			}
			s := patchSection{at: n}
			switch {
			case strings.HasPrefix(raw, patchAddFile):
				s.kind, s.path = patchAdd, strings.TrimSpace(strings.TrimPrefix(raw, patchAddFile))
			case strings.HasPrefix(raw, patchDelFile):
				s.kind, s.path = patchDelete, strings.TrimSpace(strings.TrimPrefix(raw, patchDelFile))
			default:
				s.kind, s.path = patchUpdate, strings.TrimSpace(strings.TrimPrefix(raw, patchUpdFile))
			}
			if s.path == "" {
				return nil, fmt.Errorf("line %d: the file header has no path", n)
			}
			cur = &s
		case cur == nil:
			if strings.TrimSpace(raw) == "" {
				continue
			}
			return nil, fmt.Errorf("line %d: expected a file header (*** Add File:, *** Update File: or *** Delete File:), found %q", n, clipLine(raw))
		case strings.HasPrefix(raw, patchMoveTo):
			if cur.kind != patchUpdate || len(cur.hunks) > 0 || hunk != nil {
				return nil, fmt.Errorf("line %d: *** Move to: belongs directly under *** Update File:", n)
			}
			cur.moveTo = strings.TrimSpace(strings.TrimPrefix(raw, patchMoveTo))
		case strings.TrimSpace(raw) == patchEndOfFil:
			if hunk == nil {
				return nil, fmt.Errorf("line %d: *** End of File must follow the lines of a hunk", n)
			}
			hunk.atEOF = true
		case cur.kind == patchDelete:
			if strings.TrimSpace(raw) != "" {
				return nil, fmt.Errorf("line %d: a deleted file takes no content, found %q", n, clipLine(raw))
			}
		case cur.kind == patchAdd:
			if raw == "" {
				cur.added = append(cur.added, "")
				continue
			}
			if !strings.HasPrefix(raw, "+") {
				return nil, fmt.Errorf("line %d: every line of an added file starts with +, found %q", n, clipLine(raw))
			}
			cur.added = append(cur.added, raw[1:])
		case strings.HasPrefix(raw, "@@"):
			closeHunk()
			hunk = &patchHunk{header: hunkHeader(raw)}
		default:
			if hunk == nil {
				hunk = &patchHunk{}
			}
			switch {
			case raw == "":
				hunk.lines = append(hunk.lines, patchLine{' ', ""})
			case raw[0] == ' ' || raw[0] == '-' || raw[0] == '+':
				hunk.lines = append(hunk.lines, patchLine{raw[0], raw[1:]})
			default:
				return nil, fmt.Errorf("line %d: a hunk line starts with a space, - or +, found %q", n, clipLine(raw))
			}
		}
	}
	if err := closeSection(); err != nil {
		return nil, err
	}
	if len(secs) == 0 {
		return nil, fmt.Errorf("the patch changes no file")
	}
	return secs, nil
}

func (s patchSection) check() error {
	switch s.kind {
	case patchAdd:
		if len(s.added) == 0 {
			return fmt.Errorf("line %d: %s has no + lines; an added file needs content (add an empty + line for an empty file)", s.at, s.path)
		}
	case patchUpdate:
		if len(s.hunks) == 0 && s.moveTo == "" {
			return fmt.Errorf("line %d: %s has no hunks", s.at, s.path)
		}
		for i, h := range s.hunks {
			if len(h.lines) == 0 {
				return fmt.Errorf("line %d: hunk %d of %s is empty", s.at, i+1, s.path)
			}
		}
	}
	return nil
}

// hunkHeader is the text after @@ that names where the hunk sits. A unified-diff range
// ("@@ -3,4 +3,5 @@") says nothing the matcher can use, so it counts as no header.
func hunkHeader(raw string) string {
	h := strings.TrimSpace(strings.TrimPrefix(raw, "@@"))
	if strings.HasPrefix(h, "-") && strings.Contains(h, "@@") {
		return ""
	}
	return strings.TrimSpace(strings.TrimSuffix(h, "@@"))
}

func clipLine(s string) string {
	const max = 60
	if len(s) > max {
		return strings.ToValidUTF8(s[:max], "") + "…"
	}
	return s
}
