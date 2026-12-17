package officedoc

import (
	"fmt"
	"strings"
)

// contrastMargin keeps a repaired colour clear of the limit, so rounding in a viewer cannot take it back under.
const contrastMargin = 0.05

// sceneLeaves lists the drawn nodes of a scene, the shapes inside groups included, in paint order.
func sceneLeaves(nodes []*scNode, out *[]*scNode) {
	for _, n := range nodes {
		if n.kind == "group" {
			sceneLeaves(n.kids, out)
			continue
		}
		*out = append(*out, n)
	}
}

// paintsArea reports whether n covers its box with a fill or a picture, so what is behind it is hidden.
func (n *scNode) paintsArea() bool {
	switch n.kind {
	case "image":
		return true
	case "rect", "ellipse", "path":
		return !n.fill.none
	}
	return false
}

// solidFill is the colour of n when it covers its box with one opaque colour.
func (n *scNode) solidFill() (string, bool) {
	if n.kind == "image" || n.fill.none || n.fill.grad != nil || n.fill.alpha < 0.95 || n.fill.rgb == "" {
		return "", false
	}
	return n.fill.rgb, true
}

func (n *scNode) contains(x, y float64) bool {
	return x >= n.x && x <= n.x+n.w && y >= n.y && y <= n.y+n.h
}

// backingOf lists the colours a text node sits on: the smallest bigger shape drawn before it that holds its centre,
// the way colorProblems judges a finished slide. One colour for a solid fill; for a gradient the colours at the
// corners and centre of the text box (every stop for a radial one). nil when the shape is translucent or a picture
// (the colour behind the text is then not known), or when the SVG draws nothing there.
func backingOf(text *scNode, below []*scNode) []string {
	cx, cy := text.x+text.w/2, text.y+text.h/2
	var best *scNode
	for _, o := range below {
		if !o.paintsArea() || !o.contains(cx, cy) || o.w*o.h <= text.w*text.h {
			continue
		}
		if best == nil || o.w*o.h <= best.w*best.h { // equal areas: the later one is drawn on top
			best = o
		}
	}
	if best == nil {
		return nil
	}
	if rgb, ok := best.solidFill(); ok {
		return []string{rgb}
	}
	g := best.fill.grad
	if best.kind == "image" || best.fill.none || g == nil || len(g.stops) == 0 {
		return nil
	}
	stops := make([]gradStop, len(g.stops))
	for i, s := range g.stops {
		if s.alpha < 0.95 {
			return nil
		}
		stops[i] = gradStop{pos: s.pos, color: "#" + s.rgb}
	}
	return gradientBehind(stops, g.radial, g.angle(best.w, best.h), qBox{best.x, best.y, best.w, best.h}, qBox{text.x, text.y, text.w, text.h})
}

// readableOn picks a text colour that meets need on every one of the backings, staying on the side of the original: a
// light text colour tries white first, a dark one the theme's text colour first. The last resort is a very dark shade
// of the first backing's hue, then black. "" when no colour reaches need, as with text that crosses from a dark part of
// a gradient to a light one.
func readableOn(orig string, backings []string, need float64, pal palette) string {
	light, dark := []string{"FFFFFF"}, []string{pal.Text, mixHex(backings[0], 0, 0.88), "000000"}
	order := append(append([]string{}, dark...), light...)
	var mean float64
	for _, b := range backings {
		mean += luminance(b) / float64(len(backings))
	}
	if luminance(orig) > mean {
		order = append(append([]string{}, light...), dark...)
	}
	for _, c := range order {
		if got, _ := worstContrast(c, backings); got >= need+contrastMargin {
			return strings.ToUpper(c)
		}
	}
	return ""
}

// guardContrast recolours text runs that would be hard to read on the solid or gradient shape behind them: white on orange or
// teal, pale blue on a mid blue. The author's colour stays wherever it is already readable. It returns one line per
// change, so the author sees what was done, and (stuck) one per text it could not repair.
func (d *deck) guardContrast(nodes []*scNode) (notes, stuck []string) {
	var leaves []*scNode
	sceneLeaves(nodes, &leaves)
	seen := map[string]bool{}
	for i, n := range leaves {
		if n.kind != "text" {
			continue
		}
		backings := backingOf(n, leaves[:i])
		if len(backings) == 0 {
			continue
		}
		for li := range n.lines {
			for ri := range n.lines[li].runs {
				r := &n.lines[li].runs[ri]
				if r.rgb == "" || r.alpha < 0.95 {
					continue
				}
				need := minTextContrast
				if r.size >= 18 || (r.bold && r.size >= 14) {
					need = minLargeTextContrast
				}
				got, backing := worstContrast(r.rgb, backings)
				if got >= need {
					continue
				}
				fix := readableOn(r.rgb, backings, need, d.pal)
				if fix == "" { // no one colour reads on all of what is behind the text: it needs a panel of its own
					stuck = append(stuck, fmt.Sprintf("svg text %q (%s) cannot be made readable on %s (%.1f:1; its background runs through %d colours): put a solid panel behind it",
						truncateRunes(r.text, 14), r.rgb, backing, got, len(backings)))
					continue
				}
				old, after := r.rgb, 0.0
				after, _ = worstContrast(fix, backings)
				r.rgb = fix
				if key := old + backing + fix; !seen[key] {
					seen[key] = true
					notes = append(notes, fmt.Sprintf("svg text %q: colour %s on %s had contrast %.1f:1, changed to %s (%.1f:1)",
						truncateRunes(r.text, 14), old, backing, got, fix, after))
				}
			}
		}
	}
	return notes, stuck
}
