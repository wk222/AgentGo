package officedoc

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// set_text puts new text into a shape that already has a box and a font size, so unlike create_pptx it cannot shrink
// the text to fit or pick another layout: text that does not fit is cut with an ellipsis and the rest goes to the
// speaker notes, the same as in a new deck.

// textFrame is the box of a shape in inches and the size and bullet of its first paragraph, as inspect_pptx reads them.
type textFrame struct {
	width, height, size float64
	bullet              bool
	insetX, insetY      float64 // inches, each side
}

var bodyPrRE = regexp.MustCompile(`<a:bodyPr\b[^>]*>`)

// insetsOf reads the text insets of the shape's text body in inches; the defaults (0.1 and 0.05) where it sets none.
func insetsOf(shapeXML []byte) (x, y float64) {
	tag := string(bodyPrRE.Find(shapeXML))
	read := func(attr string, def float64) float64 {
		if m := regexp.MustCompile(`\s` + attr + `="(\d+)"`).FindStringSubmatch(tag); m != nil {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return v / 914400
			}
		}
		return def
	}
	return (read("lIns", 0.1) + read("rIns", 0.1)) / 2, (read("tIns", 0.05) + read("bIns", 0.05)) / 2
}

// styleView is the package as inspect_pptx would read it, so that sizes and boxes can be resolved through the layout,
// the master and the theme.
func (p *editPkg) styleView() *pptxPackage {
	view := &pptxPackage{parts: map[string][]byte{}}
	for _, name := range p.names() {
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			if b, err := p.get(name); err == nil {
				view.parts[name] = b
			}
		}
	}
	return view
}

// frameOf resolves the shape with the given id on a slide; false when its box or font size cannot be told.
func (e *pptxEditor) frameOf(slidePart string, id int) (textFrame, bool) {
	view := e.pkg.styleView()
	w, _ := view.slideSize()
	styles, _ := view.slideStyles(slidePart, w)
	for _, st := range styles {
		if st.id != id || st.widthIn <= 0 || st.heightIn <= 0 || len(st.Paras) == 0 {
			continue
		}
		for _, r := range st.Paras[0].Runs {
			if r.SizePt > 0 {
				return textFrame{width: st.widthIn, height: st.heightIn, size: r.SizePt, bullet: st.Paras[0].Bullet}, true
			}
		}
	}
	return textFrame{}, false
}

// fitText returns text cut to the frame, and what was cut off ("" when it all fits).
func (f textFrame) fitText(text string) (kept, cut string) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n"), "\r\n", "\n"), "\n")
	ps := make([]para, len(lines))
	for i, ln := range lines {
		ps[i] = para{text: ln, size: f.size, bullet: f.bullet}
	}
	ps, cut = clampParas(textBlock{widthIn: f.width, heightIn: f.height, insetX: f.insetX, insetY: f.insetY}, ps)
	if cut == "" {
		return text, ""
	}
	kept = ""
	for i, p := range ps {
		if i > 0 {
			kept += "\n"
		}
		kept += p.text
	}
	return kept, cut
}

// shrinksItself reports a shape whose own text box says to resize the text or the box: it does not overflow.
func shrinksItself(shapeXML []byte) bool {
	s := string(shapeXML)
	return strings.Contains(s, "<a:normAutofit") || strings.Contains(s, "<a:spAutoFit")
}

// spillToNotes tells the caller about text that was cut and keeps it in the slide's speaker notes, after what is
// there already, so nothing the author wrote is lost.
func (e *pptxEditor) spillToNotes(slide int, what, cut string) {
	msg := fmt.Sprintf("slide %d: the new text of %s did not fit its box at the size it already has and was cut with an ellipsis (%d characters)",
		slide, what, len([]rune(cut)))
	block := fmt.Sprintf("【%s放不下，页面上已截断，被截掉的原文】\n%s", what, cut)
	if old := e.notesText(slide); strings.TrimSpace(old) != "" {
		block = old + "\n\n" + block
	}
	if _, err := e.setNotes(pptxOp{Slide: slide, Text: block}); err != nil {
		msg += fmt.Sprintf("; it could not be kept in the speaker notes (%v); the cut text is: %s", err, cut)
	} else {
		msg += "; the cut text is in the speaker notes"
	}
	e.notes = append(e.notes, msg)
}

// notesText is the speaker notes of a slide, one paragraph per line; "" when it has none.
func (e *pptxEditor) notesText(slide int) string {
	part, err := e.slidePart(slide)
	if err != nil {
		return ""
	}
	for _, r := range e.pkg.rels(part) {
		if r.Type != relBase+"notesSlide" {
			continue
		}
		b, err := e.pkg.get(r.Target)
		if err != nil {
			return ""
		}
		sc, err := scanSlide(b)
		if err != nil {
			return ""
		}
		i, err := sc.pickShape("body", func(sh scanShape) bool { return sh.hasPh && sh.phType == "body" && sh.kind == "sp" })
		if err != nil {
			return ""
		}
		var lines []string
		for _, p := range sc.shapes[i].paras {
			lines = append(lines, sc.paraText(p))
		}
		return strings.TrimRight(strings.Join(lines, "\n"), "\n")
	}
	return ""
}
