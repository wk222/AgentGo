package officedoc

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	// maxHueFamilies is how many different colours a deck may use besides greys: the main colour, a second one,
	// an accent, and one more for a chart series that needs telling apart.
	maxHueFamilies = 4
	// hueBin is the width of one colour family in degrees.
	hueBin = 30.0
	// minTextContrast is the WCAG AA contrast ratio for body text; minLargeTextContrast the one for text that is
	// large (18 pt, or 14 pt bold).
	minTextContrast      = 4.5
	minLargeTextContrast = 3.0
)

func luminance(hex string) float64 {
	r, g, b := hexRGB(strings.TrimPrefix(hex, "#"))
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// hueFamily is the colour family of a colour, or -1 for greys, near-black and near-white, which belong to every
// palette.
func hueFamily(hex string) int {
	r, g, b := hexRGB(strings.TrimPrefix(hex, "#"))
	h, s, l := rgbToHSL(r, g, b)
	if s < 0.25 || l < 0.1 || l > 0.93 {
		return -1
	}
	return int(h/hueBin) % int(360/hueBin)
}

// What is behind a text is not known when it is a picture, or a page whose background could not be read. These say which.
const (
	underPicture    = "a picture"
	underPagePhoto  = "a picture background"
	underUnreadable = "a background that could not be read"
)

// behind lists the colours the text of shape i sits on: its own fill, else the smallest bigger shape around its centre,
// else the page. A gradient (on a shape or the page) gives the colours at the corners and centre of the text box, a
// translucent fill the colour it makes over what lies under it. When the colour is not known the list is empty and
// the second result says what is behind the text.
func (s qSlide) behind(i int) ([]string, string) {
	sh := s.shapes[i]
	if isColor(sh.Fill) || sh.grad != nil {
		return s.shows(sh, i, sh.box)
	}
	return s.under(i, sh.box.area(), sh.box)
}

// under is what shows through at over, below the shape self of the given area.
func (s qSlide) under(self int, area float64, over qBox) ([]string, string) {
	cx, cy := over.centre()
	best, bestArea, picArea := -1, math.MaxFloat64, math.MaxFloat64
	for j, o := range s.shapes {
		if j == self || !o.hasBox || !(isColor(o.Fill) || o.grad != nil) || !o.box.contains(cx, cy) || o.box.area() <= area {
			continue
		}
		if a := o.box.area(); a <= bestArea { // equal areas: the later shape is on top
			best, bestArea = j, a
		}
	}
	for _, p := range s.pics {
		if p.hasBox && p.box.contains(cx, cy) && p.box.area() > area {
			picArea = math.Min(picArea, p.box.area())
		}
	}
	switch {
	case picArea < bestArea:
		return nil, underPicture
	case best >= 0:
		return s.shows(s.shapes[best], best, over)
	case isColor(s.bg):
		return []string{s.bg}, ""
	case s.bgGrad != nil:
		return gradientBehind(s.bgGrad.stops, s.bgGrad.radial, s.bgGrad.deg, s.page, over), ""
	case s.bgPicture:
		return nil, underPagePhoto
	}
	return nil, underUnreadable
}

// shows is the colours shape o (index j) puts over the box over.
func (s qSlide) shows(o qShape, j int, over qBox) ([]string, string) {
	switch {
	case o.grad != nil:
		return gradientBehind(o.grad.stops, o.grad.radial, o.grad.deg, o.box, over), ""
	case o.fillAlpha > 0:
		below, why := s.under(j, o.box.area(), over)
		if why != "" {
			return nil, why
		}
		out := make([]string, len(below))
		for k, b := range below {
			out[k] = lerpHex(b, o.Fill, o.fillAlpha)
		}
		return out, ""
	}
	return []string{o.Fill}, ""
}
func isColor(c string) bool { return len(c) == 7 && c[0] == '#' }

// colorProblems finds text that is hard to read against what is behind it, and decks that use too many colours.
func colorProblems(d *qDeck) []qFinding {
	var out []qFinding
	families := map[int]string{}
	note := func(c string) {
		if f := hueFamily(c); f >= 0 && families[f] == "" {
			families[f] = c
		}
	}
	for _, s := range d.slides {
		seen := map[string]bool{}
		for i, sh := range s.shapes {
			note(sh.Fill)
			if !sh.hasBox {
				d.unmeasured++
				continue
			}
			bgs, why := s.behind(i)
			for _, p := range sh.Paras {
				for _, run := range p.Runs {
					if !isColor(run.Color) {
						continue
					}
					note(run.Color)
					if why != "" {
						d.unmeasured++
						if key := "~" + why; !seen[key] && why != underUnreadable { // once a slide for each kind of background
							seen[key] = true
							d.notMeasured = append(d.notMeasured, qFinding{s.n, fmt.Sprintf("text %q sits on %s, so its contrast was not measured; check it in render_pptx", clipText(sh.text(), 14), why)})
						}
						continue
					}
					need := minTextContrast
					if run.SizePt >= 18 || (run.Bold && run.SizePt >= 14) {
						need = minLargeTextContrast
					}
					got, bg := worstContrast(run.Color, bgs)
					key := run.Color + bg
					if got < need && !seen[key] {
						seen[key] = true
						out = append(out, qFinding{s.n, fmt.Sprintf("text %q (%s, %.0f pt) on %s has contrast %.1f:1, needs %.1f:1",
							clipText(run.Text, 14), run.Color, run.SizePt, bg, got, need)})
					}
				}
			}
		}
	}
	if len(families) > maxHueFamilies {
		var names []string
		var fams []int
		for f := range families {
			fams = append(fams, f)
		}
		sort.Ints(fams)
		for _, f := range fams {
			names = append(names, fmt.Sprintf("%s(%d°)", families[f], f*int(hueBin)))
		}
		out = append(out, qFinding{0, fmt.Sprintf("the deck uses %d colour families, at most %d: %s", len(families), maxHueFamilies, strings.Join(names, " "))})
	}
	return out
}
