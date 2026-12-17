package officedoc

import (
	"fmt"
	"strings"
)

const (
	// sparseShare is the share of the body area below which a bullets page counts as sparse. At body sizes of 22 pt and
	// less, two to four short points fill the top third of the page and leave the rest empty.
	sparseShare = 0.40
	// A sparse page gets one card per point: cards fill the body area, so the page has something on it all the way down.
	cardGap     = 0.22
	maxCardH    = 1.35
	cardBarW    = 0.09
	cardTopBias = 0.4 // share of the spare height left above the cards; the optical centre sits above the middle
)

// bulletGroups splits a bullets list into points, each followed by its "- " sub points. A sub point with no point
// before it starts a group of its own.
func bulletGroups(items []string) [][]string {
	var groups [][]string
	for _, raw := range items {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "- ") && len(groups) > 0 {
			groups[len(groups)-1] = append(groups[len(groups)-1], raw)
			continue
		}
		groups = append(groups, []string{raw})
	}
	return groups
}

// wantsCards reports whether a bullets page is sparse: two or more points whose text takes less than sparseShare of
// the body area. A template's layouts have their own body placeholder, so cards are for the built-in layouts only.
func (d *deck) wantsCards(in pptxSlideIn, bodyNeed, bodyHeight float64) bool {
	return d.tpl == nil && len(bulletGroups(in.Bullets)) >= 2 && bodyNeed < sparseShare*bodyHeight
}

func cardParas(group []string, size float64, pal palette) []para {
	ps := bulletParas(group, size, pal)
	for i := range ps {
		if ps[i].level == 0 { // the bar or the number marks the point; only sub points keep a bullet
			ps[i].bullet = false
		}
	}
	return ps
}

// cardStyle is how a card marks its point. Sparse pages that follow each other alternate the two, so a run of them is
// not one construction repeated.
type cardStyle struct {
	numbered bool
	insetX   float64 // the card's text starts this far from its left edge
}

var cardStyles = [2]cardStyle{{insetX: 0.4}, {numbered: true, insetX: 1.25}}

const chipSize = 0.62

// cardBulletsSlide lays each point of a sparse bullets page on a card, spread over the body area.
func (d *deck) cardBulletsSlide(in pptxSlideIn) *slide {
	groups := bulletGroups(in.Bullets)
	n := float64(len(groups))
	style := cardStyles[d.cardPages%2]
	d.cardPages++
	s := d.contentSlide(layoutTitleOnly, in.Title, in.Notes)
	bodyH := d.fr.h - 0.1
	cardH := min((bodyH-cardGap*(n-1))/n, maxCardH)
	tb := textBlock{widthIn: d.fr.w, heightIn: cardH, insetX: style.insetX, insetY: 0.12}

	// One size for every card: the largest at which the fullest card fits.
	size := 22.0
	for _, g := range groups {
		_, sz, _ := fitParas(tb, []float64{22, 20, 18, 16, 14}, func(sz float64) []para { return cardParas(g, sz, d.pal) })
		size = min(size, sz)
	}
	top := d.fr.y + (bodyH-(n*cardH+cardGap*(n-1)))*cardTopBias
	var steps []revealStep
	for i, g := range groups {
		y := top + float64(i)*(cardH+cardGap)
		ps, cut := clampParas(tb, cardParas(g, size, d.pal)) // a point too long for its card at the smallest size is cut
		d.spill(s, fmt.Sprintf("第 %d 点", i+1), cut)
		s.box(d.fr.x, y, d.fr.w, cardH, ps, boxOpts{name: fmt.Sprintf("Point %d", i+1), fill: d.pal.Surface, anchor: "ctr", insetX: style.insetX, insetY: 0.12})
		step := revealStep{{id: s.next, text: true}} // the box just took the last id
		if style.numbered {
			s.box(d.fr.x+0.3, y+(cardH-chipSize)/2, chipSize, chipSize, []para{{text: fmt.Sprint(i + 1), size: 20, bold: true, color: "FFFFFF", align: "ctr"}},
				boxOpts{name: fmt.Sprintf("Number %d", i+1), fill: d.pal.Primary, prst: "ellipse", anchor: "ctr", insetX: 0.02, insetY: 0.02})
			step = append(step, revealPart{id: s.next, text: true})
		} else {
			s.deco("Deco point bar", d.fr.x, y, cardBarW, cardH, d.pal.Secondary, 0, "rect")
			step = append(step, revealPart{id: s.next})
		}
		steps = append(steps, step)
	}
	built := s.finish()
	if by, _ := revealMode(in.Reveal, "bullets"); by { // one card, with its bar or number, per click; sub points travel with their point
		built.timing = revealShapesTimingXML(steps)
	}
	return built
}
