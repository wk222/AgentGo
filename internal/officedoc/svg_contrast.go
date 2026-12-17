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
// corners and centre of the text box (every stop for a radial one); for a translucent fill the colours it makes over
// whatever lies under it. nil when a picture is behind the text or nothing is drawn there (the colour is not known).
func backingOf(text *scNode, below []*scNode) []string {
	return backingUnder(qBox{text.x, text.y, text.w, text.h}, below)
}

// backingUnder is backingOf for the region over, which is smaller than the shapes in below that can hold it.
func backingUnder(over qBox, below []*scNode) []string {
	cx, cy := over.centre()
	best := -1
	for i, o := range below {
		if !o.paintsArea() || !o.contains(cx, cy) || o.w*o.h <= over.area() {
			continue
		}
		if best < 0 || o.w*o.h <= below[best].w*below[best].h { // equal areas: the later one is drawn on top
			best = i
		}
	}
	if best < 0 || below[best].kind == "image" {
		return nil
	}
	o := below[best]
	if rgb, ok := o.solidFill(); ok {
		return []string{rgb}
	}
	if o.fill.grad == nil {
		if o.fill.rgb == "" {
			return nil
		}
		under := backingUnder(over, below[:best])
		for i, b := range under {
			under[i] = lerpHex(b, "#"+o.fill.rgb, o.fill.alpha)
		}
		return under
	}
	g := o.fill.grad
	if len(g.stops) == 0 {
		return nil
	}
	stops := make([]gradStop, len(g.stops))
	for i, s := range g.stops {
		if s.alpha < 0.95 {
			return nil
		}
		stops[i] = gradStop{pos: s.pos, color: "#" + s.rgb}
	}
	return gradientBehind(stops, g.radial, g.angle(o.w, o.h), qBox{o.x, o.y, o.w, o.h}, over)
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
