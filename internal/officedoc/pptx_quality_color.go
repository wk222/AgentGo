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

// backdrop is the colour a text box sits on: its own fill, else the smallest filled shape around its centre, else the page.
func (s qSlide) backdrop(i int) string {
	sh := s.shapes[i]
	if isColor(sh.Fill) {
		return sh.Fill
	}
	cx, cy := sh.box.centre()
	best, bestArea := "", math.MaxFloat64
	for j, o := range s.shapes {
		if j == i || !o.hasBox || !isColor(o.Fill) || !o.box.contains(cx, cy) || o.box.area() <= sh.box.area() {
			continue
		}
		if o.box.area() < bestArea {
			best, bestArea = o.Fill, o.box.area()
		}
	}
	if best != "" {
		return best
	}
	return s.bg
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
			bg := s.backdrop(i)
			for _, p := range sh.Paras {
				for _, run := range p.Runs {
					if !isColor(run.Color) {
						continue
					}
					note(run.Color)
					if !isColor(bg) {
						d.unmeasured++
						continue
					}
					need := minTextContrast
					if run.SizePt >= 18 || (run.Bold && run.SizePt >= 14) {
						need = minLargeTextContrast
					}
					key := run.Color + bg
					if got := contrastRatio(run.Color, bg); got < need && !seen[key] {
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
