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

// backingOf is the solid colour a text node sits on: the smallest bigger shape drawn before it that holds its centre,
// the way colorProblems judges a finished slide. "" when that shape is a gradient, a translucent fill or a picture
// (the colour behind the text is then not one colour), or when the SVG draws nothing there.
func backingOf(text *scNode, below []*scNode) string {
	cx, cy := text.x+text.w/2, text.y+text.h/2
	var best *scNode
	for _, o := range below {
		if !o.paintsArea() || !o.contains(cx, cy) || o.w*o.h <= text.w*text.h {
			continue
		}
		if best == nil || o.w*o.h < best.w*best.h {
			best = o
		}
	}
	if best == nil {
		return ""
	}
	rgb, _ := best.solidFill()
	return rgb
}

// readableOn picks a text colour that meets need on backing, staying on the side of the original: a light text
// colour tries white first, a dark one the theme's text colour first. The last resort is a very dark shade of the
// backing's own hue, then black. "" when no colour reaches need.
func readableOn(orig, backing string, need float64, pal palette) string {
	light, dark := []string{"FFFFFF"}, []string{pal.Text, mixHex(backing, 0, 0.88), "000000"}
	order := append(append([]string{}, dark...), light...)
	if luminance(orig) > luminance(backing) {
		order = append(append([]string{}, light...), dark...)
	}
	for _, c := range order {
		if contrastRatio(c, backing) >= need+contrastMargin {
			return strings.ToUpper(c)
		}
	}
	return ""
}

// guardContrast recolours text runs that would be hard to read on the solid shape behind them: white on orange or
// teal, pale blue on a mid blue. The author's colour stays wherever it is already readable. It returns one line per
// change, so the author sees what was done.
func (d *deck) guardContrast(nodes []*scNode) []string {
	var leaves []*scNode
	sceneLeaves(nodes, &leaves)
	var notes []string
	seen := map[string]bool{}
	for i, n := range leaves {
		if n.kind != "text" {
			continue
		}
		backing := backingOf(n, leaves[:i])
		if backing == "" {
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
				got := contrastRatio(r.rgb, backing)
				if got >= need {
					continue
				}
				fix := readableOn(r.rgb, backing, need, d.pal)
				if fix == "" {
					continue
				}
				old := r.rgb
				r.rgb = fix
				if key := old + backing + fix; !seen[key] {
					seen[key] = true
					notes = append(notes, fmt.Sprintf("svg text %q: colour %s on %s had contrast %.1f:1, changed to %s (%.1f:1)",
						truncateRunes(r.text, 14), old, backing, got, fix, contrastRatio(fix, backing)))
				}
			}
		}
	}
	return notes
}
