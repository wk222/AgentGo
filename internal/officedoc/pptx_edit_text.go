package officedoc

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---- shape selection ------------------------------------------------------

// shapeLabel describes a shape in an error message so the next call can name it.
func (s *slideScan) shapeLabel(i int) string {
	sh := s.shapes[i]
	var text string
	for _, p := range sh.paras {
		if t := strings.TrimSpace(s.paraText(p)); t != "" {
			text = t
			break
		}
	}
	if utf8.RuneCountInString(text) > 24 {
		text = string([]rune(text)[:24]) + "…"
	}
	label := fmt.Sprintf("%q (#%d)", sh.name, sh.id)
	if text != "" {
		label += " " + strconv.Quote(text)
	}
	return label
}

func (s *slideScan) listShapes(match func(scanShape) bool) string {
	var out []string
	for i, sh := range s.shapes {
		if match(sh) {
			out = append(out, s.shapeLabel(i))
		}
	}
	if len(out) == 0 {
		return "none"
	}
	if len(out) > 12 {
		out = append(out[:12], "…")
	}
	return strings.Join(out, "; ")
}

func isTextShape(sh scanShape) bool { return sh.kind == "sp" && len(sh.paras) > 0 }

// pickShape resolves ref to one shape: title, body, #id, an exact name, or text
// that only one shape contains.
func (s *slideScan) pickShape(ref string, match func(scanShape) bool) (int, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1, fmt.Errorf("shape is required; shapes here: %s", s.listShapes(match))
	}
	low := strings.ToLower(ref)
	var hits []int
	collect := func(ok func(i int, sh scanShape) bool) {
		hits = hits[:0]
		for i, sh := range s.shapes {
			if match(sh) && ok(i, sh) {
				hits = append(hits, i)
			}
		}
	}
	switch low {
	case "title":
		collect(func(_ int, sh scanShape) bool { return sh.hasPh && (sh.phType == "title" || sh.phType == "ctrTitle") })
	case "body":
		collect(func(_ int, sh scanShape) bool {
			return sh.hasPh && (sh.phType == "body" || sh.phType == "obj" || sh.phType == "subTitle")
		})
	}
	if len(hits) == 0 && strings.HasPrefix(low, "#") {
		if id, err := strconv.Atoi(low[1:]); err == nil {
			collect(func(_ int, sh scanShape) bool { return sh.id == id })
		}
	}
	if len(hits) == 0 {
		collect(func(_ int, sh scanShape) bool { return strings.EqualFold(sh.name, ref) })
	}
	if len(hits) == 0 {
		collect(func(i int, sh scanShape) bool {
			if sh.kind == "pic" {
				return strings.Contains(strings.ToLower(sh.descr), low)
			}
			for _, p := range sh.paras {
				if strings.Contains(s.paraText(p), ref) {
					return true
				}
			}
			return false
		})
	}
	switch len(hits) {
	case 0:
		return -1, fmt.Errorf("no shape matches %q; shapes here: %s", ref, s.listShapes(match))
	case 1:
		return hits[0], nil
	}
	cands := make([]string, len(hits))
	for k, i := range hits {
		cands[k] = s.shapeLabel(i)
	}
	return -1, fmt.Errorf("%q matches %d shapes (%s); use #id to pick one", ref, len(hits), strings.Join(cands, "; "))
}

// ---- replace_text ---------------------------------------------------------

// replaceText rewrites every occurrence of find inside a paragraph, even when
// PowerPoint split it over several runs. The first run touched keeps its
// formatting and takes the replacement; the others lose only the matched part.
func (s *slideScan) replaceText(find, repl string) ([]textEdit, int) {
	var edits []textEdit
	count := 0
	for pi, p := range s.paras {
		if len(p.runs) == 0 {
			continue
		}
		whole := s.paraText(pi)
		if !strings.Contains(whole, find) {
			continue
		}
		texts := make([]string, len(p.runs))
		starts := make([]int, len(p.runs))
		pos := 0
		for i, r := range p.runs {
			texts[i] = s.runText(r)
			starts[i] = pos
			pos += len(texts[i])
		}
		runAt := func(off int) int {
			for i := len(texts) - 1; i >= 0; i-- {
				if off >= starts[i] {
					return i
				}
			}
			return 0
		}
		var spans [][2]int
		for from := 0; ; {
			i := strings.Index(whole[from:], find)
			if i < 0 {
				break
			}
			spans = append(spans, [2]int{from + i, from + i + len(find)})
			from += i + len(find)
		}
		changed := map[int]bool{}
		for k := len(spans) - 1; k >= 0; k-- {
			a, b := spans[k][0], spans[k][1]
			ra, rb := runAt(a), runAt(b-1)
			if ra == rb {
				texts[ra] = texts[ra][:a-starts[ra]] + repl + texts[ra][b-starts[ra]:]
			} else {
				texts[ra] = texts[ra][:a-starts[ra]] + repl
				texts[rb] = texts[rb][b-starts[rb]:]
				for m := ra + 1; m < rb; m++ {
					texts[m] = ""
				}
			}
			for m := ra; m <= rb; m++ {
				changed[m] = true
			}
			count++
		}
		for i := range texts {
			if changed[i] {
				edits = append(edits, textEdit{p.runs[i].from, p.runs[i].to, escapeXML(texts[i])})
			}
		}
	}
	return edits, count
}

// ---- set_text -------------------------------------------------------------

var (
	pPrRE   = regexp.MustCompile(`(?s)<a:pPr\b[^>]*/>|<a:pPr\b[^>]*>.*?</a:pPr>`)
	rPrRE   = regexp.MustCompile(`(?s)<a:rPr\b[^>]*/>|<a:rPr\b[^>]*>.*?</a:rPr>`)
	nonEmpt = regexp.MustCompile(`\S`)
)

// setText replaces the paragraphs of shape i. The first paragraph's paragraph
// and run properties are reused for every new paragraph, so the font, size and
// bullet the author chose carry over.
func (s *slideScan) setText(i int, text string) (textEdit, error) {
	sh := s.shapes[i]
	if len(sh.paras) == 0 {
		return textEdit{}, fmt.Errorf("shape %q has no text body", sh.name)
	}
	first, last := s.paras[sh.paras[0]], s.paras[sh.paras[len(sh.paras)-1]]
	raw := string(s.src[first.start:first.end])
	pPr := ""
	if loc := pPrRE.FindStringIndex(raw); loc != nil && !strings.Contains(raw[:loc[0]], "<a:r>") {
		pPr = raw[loc[0]:loc[1]]
	}
	rPr := rPrRE.FindString(raw)
	if rPr == "" {
		rPr = `<a:rPr lang="zh-CN" altLang="en-US" dirty="0"/>`
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n"), "\r\n", "\n"), "\n") {
		b.WriteString(`<a:p>` + withDirection(pPr, isRTL(line)))
		if nonEmpt.MatchString(line) {
			base := rPr
			if lang := paraLang(line); lang != "zh-CN" { // Chinese and Latin text keep the language the author set
				base = withLang(rPr, lang)
			}
			for _, run := range splitEmoji(line) {
				rp := base
				if run.emoji {
					rp = emojiRPr(base)
				}
				b.WriteString(`<a:r>` + rp + `<a:t>` + escapeXML(run.text) + `</a:t></a:r>`)
			}
		}
		b.WriteString(`</a:p>`)
	}
	return textEdit{first.start, last.end, b.String()}, nil
}

// ---- applying the text ops ------------------------------------------------

func (e *pptxEditor) slideScan(slide int) (*slideScan, string, error) {
	part, err := e.slidePart(slide)
	if err != nil {
		return nil, "", err
	}
	b, err := e.pkg.get(part)
	if err != nil {
		return nil, "", err
	}
	sc, err := scanSlide(b)
	if err != nil {
		return nil, "", fmt.Errorf("slide %d is not well-formed XML: %w", slide, err)
	}
	return sc, part, nil
}

func (e *pptxEditor) replaceText(op pptxOp) (string, error) {
	if op.Find == "" {
		return "", errors.New("find is required")
	}
	slides, err := e.slideRefs()
	if err != nil {
		return "", err
	}
	targets := []int{}
	if op.Slide > 0 {
		targets = append(targets, op.Slide)
	} else {
		for i := range slides {
			targets = append(targets, i+1)
		}
	}
	total, touched := 0, 0
	for _, n := range targets {
		sc, part, err := e.slideScan(n)
		if err != nil {
			return "", err
		}
		edits, c := sc.replaceText(op.Find, op.Replace)
		if c == 0 {
			continue
		}
		e.pkg.put(part, splice(sc.src, edits))
		total += c
		touched++
	}
	if total == 0 {
		return "", fmt.Errorf("%q was not found on the slides (text inside charts and pictures is not searched, and a phrase broken by a line break does not match)", op.Find)
	}
	return fmt.Sprintf("replaced %d occurrence(s) on %d slide(s)", total, touched), nil
}

func (e *pptxEditor) setText(op pptxOp) (string, error) {
	sc, part, err := e.slideScan(op.Slide)
	if err != nil {
		return "", err
	}
	i, err := sc.pickShape(op.Shape, isTextShape)
	if err != nil {
		return "", fmt.Errorf("slide %d: %w", op.Slide, err)
	}
	text, cut := op.Text, ""
	if sh := sc.shapes[i]; !shrinksItself(sc.src[sh.start:sh.end]) {
		if fr, ok := e.frameOf(part, sh.id); ok {
			fr.insetX, fr.insetY = insetsOf(sc.src[sh.start:sh.end])
			text, cut = fr.fitText(op.Text)
		}
	}
	ed, err := sc.setText(i, text)
	if err != nil {
		return "", err
	}
	e.pkg.put(part, splice(sc.src, []textEdit{ed}))
	label := sc.shapeLabel(i)
	if cut != "" {
		e.spillToNotes(op.Slide, label, cut)
	}
	return fmt.Sprintf("slide %d: text of %s replaced", op.Slide, label), nil
}

func (e *pptxEditor) setNotes(op pptxOp) (string, error) {
	part, err := e.slidePart(op.Slide)
	if err != nil {
		return "", err
	}
	notes := ""
	for _, r := range e.pkg.rels(part) {
		if r.Type == relBase+"notesSlide" {
			notes = r.Target
		}
	}
	if notes == "" {
		if notes, err = e.addNotesPage(op.Slide, part); err != nil {
			return "", err
		}
	}
	b, _ := e.pkg.get(notes)
	sc, err := scanSlide(b)
	if err != nil {
		return "", err
	}
	i, err := sc.pickShape("body", func(sh scanShape) bool { return sh.hasPh && sh.phType == "body" && sh.kind == "sp" })
	if err != nil {
		return "", fmt.Errorf("slide %d notes page has no notes text placeholder", op.Slide)
	}
	ed, err := sc.setText(i, op.Text)
	if err != nil {
		return "", err
	}
	e.pkg.put(notes, splice(sc.src, []textEdit{ed}))
	return fmt.Sprintf("slide %d: speaker notes set", op.Slide), nil
}

// addNotesPage gives a slide its first notes page; the deck must already have a
// notes master (decks that never carried notes do not, and building one is
// beyond an in-place edit).
func (e *pptxEditor) addNotesPage(slide int, slidePart string) (string, error) {
	var master string
	for _, r := range e.pkg.rels("ppt/presentation.xml") {
		if r.Type == relBase+"notesMaster" {
			master = r.Target
		}
	}
	if master == "" {
		return "", fmt.Errorf("slide %d has no notes page and the deck has no notes master to base one on; recreate the deck with create_pptx notes, or add notes in PowerPoint once", slide)
	}
	name := e.pkg.freePart("ppt/notesSlides/notesSlide", ".xml")
	e.pkg.putText(name, notesSlideXML(" "))
	e.pkg.ensureContentType(name, pmlPrefix+"notesSlide+xml")
	e.pkg.setRels(name, []tplRel{
		{ID: "rId1", Type: relBase + "notesMaster", Raw: relTarget(name, master)},
		{ID: "rId2", Type: relBase + "slide", Raw: relTarget(name, slidePart)},
	})
	rels := e.pkg.rels(slidePart)
	e.pkg.setRels(slidePart, append(rels, tplRel{ID: nextRID(rels), Type: relBase + "notesSlide", Raw: relTarget(slidePart, name)}))
	return name, nil
}
