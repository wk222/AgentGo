package officedoc

import (
	"fmt"
	"strings"
	"unicode"
)

const ellipsis = "…"

// clampParas shortens ps from the end until they fit the block, closing the kept text with an ellipsis. It returns
// the paragraphs to draw and the text that was taken off ("" when everything fit), so the caller can keep it.
func clampParas(tb textBlock, ps []para) ([]para, string) {
	if tb.fits(ps) || len(ps) == 0 {
		return ps, ""
	}
	total := 0
	for _, p := range ps {
		total += len([]rune(p.text))
	}
	// The height grows with the number of kept characters, so the largest count that fits is found by bisection.
	lo, hi := 0, total
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if kept, _ := keepRunes(ps, mid); tb.fits(kept) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	kept, cut := keepRunes(ps, lo)
	return kept, cut
}

// keepRunes keeps the first n characters of the paragraphs. The last kept paragraph ends with an ellipsis when
// anything is left off; the text left off comes back with its paragraphs on separate lines.
func keepRunes(ps []para, n int) ([]para, string) {
	var kept []para
	left := n
	for i, p := range ps {
		rs := []rune(p.text)
		if left >= len(rs) {
			kept = append(kept, p)
			left -= len(rs)
			continue
		}
		at := wordStart(rs, left)
		cut := []string{string(rs[at:])}
		for _, q := range ps[i+1:] {
			cut = append(cut, q.text)
		}
		switch {
		case at > 0:
			p.text = closeCut(string(rs[:at]))
			kept = append(kept, p)
		case len(kept) > 0:
			kept[len(kept)-1].text = closeCut(kept[len(kept)-1].text)
		default: // never leave the box empty
			p.text = ellipsis
			kept = append(kept, p)
		}
		return kept, stripBold(strings.Join(cut, "\n"))
	}
	return kept, ""
}

// wordStart moves a cut that falls inside a run of letters or digits back to where the run starts, so that "cache"
// is not left as "cac…". A run longer than 24 characters is cut where it is.
func wordStart(rs []rune, at int) int {
	if at <= 0 || at >= len(rs) || !isWord(rs[at-1]) || !isWord(rs[at]) {
		return at
	}
	i := at
	for i > 0 && isWord(rs[i-1]) && at-i < 24 {
		i--
	}
	if i == 0 || at-i >= 24 {
		return at
	}
	return i
}

func isWord(r rune) bool { return r < 0x2E80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

// closeCut ends cut text with an ellipsis, after dropping the space and punctuation it would hang on.
func closeCut(s string) string {
	s = strings.TrimRight(s, " \t，、；：,;:.。")
	if strings.Count(s, "**")%2 != 0 { // a bold span cut open would show its markers
		s = strings.ReplaceAll(s, "**", "")
	}
	return s + ellipsis
}

// tplFit cuts text written into a template's placeholder, whose own size and box the generator does not control: it is
// judged at size pt in a box width inches wide and lines lines tall. It returns the text to draw, and the part cut off goes
// to the slide's notes like any other text that did not fit.
func (d *deck) tplFit(s *sb, what, text string, width, size float64, lines int) string {
	box := textBlock{widthIn: width, heightIn: float64(lines) * size * lineFactor / ptPerInch}
	ps, cut := clampParas(box, []para{{text: text, size: size}})
	d.spill(s, what, cut)
	return ps[0].text
}

// spill records text a slide had no room for: a warning for the caller, and the full text in the notes so nothing the
// user wrote is lost.
func (d *deck) spill(s *sb, what, cut string) {
	if cut == "" {
		return
	}
	d.warn("%s did not fit the slide even at the smallest size and was cut with an ellipsis (%d characters; the full text is in the notes); shorten it or split the slide",
		what, len([]rune(cut)))
	note := fmt.Sprintf("【%s放不下，页面上已截断，被截掉的原文】\n%s", what, cut)
	if strings.TrimSpace(s.notes) != "" {
		note = s.notes + "\n\n" + note
	}
	s.notes = note
}
