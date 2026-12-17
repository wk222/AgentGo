package officedoc

import (
	"fmt"
	"sort"
	"strings"
)

const (
	// minOverlap is the share of the smaller shape that has to be covered before two shapes count as overlapping;
	// below it the boxes only touch.
	minOverlap = 0.08
	// insidePanel is the share of the smaller shape inside the larger from which it counts as sitting in it.
	insidePanel = 0.9
	// offSlidePx is how far a shape may reach past the slide edge, in pixels of a 1280 pixel wide slide.
	offSlidePx = 4.0
)

type qItem struct {
	name   string
	kind   string
	box    qBox
	filled bool // a colour fill: a card or a panel other shapes may sit on
}

// contentItems are the shapes of a slide that carry something to read or look at; decoration, footers and
// shapes without a measured box are left out.
func contentItems(s qSlide) []qItem {
	var out []qItem
	for _, sh := range s.shapes {
		if !sh.hasBox || sh.isChrome() || sh.Kind == "group" || sh.Kind == "picture" {
			continue
		}
		if sh.Kind == "shape" && sh.text() == "" && !isColor(sh.Fill) {
			continue
		}
		out = append(out, qItem{sh.Name, sh.Kind, sh.box, isColor(sh.Fill)})
	}
	for _, p := range s.pics {
		if p.hasBox {
			out = append(out, qItem{p.name, "picture", p.box, false})
		}
	}
	return out
}

// overlapProblems finds content that lies on other content, and content that runs off the slide. A shape inside
// a filled card or panel is how slides are built and is left alone.
func overlapProblems(d *qDeck) []qFinding {
	slidePxH := 1280 * d.slideH / d.slideW
	var out []qFinding
	for _, s := range d.slides {
		items := contentItems(s)
		for _, it := range items {
			if it.box.x < -offSlidePx || it.box.y < -offSlidePx || it.box.x+it.box.w > 1280+offSlidePx || it.box.y+it.box.h > slidePxH+offSlidePx {
				out = append(out, qFinding{s.n, fmt.Sprintf("%s %q reaches past the edge of the slide", it.kind, it.name)})
			}
		}
		for i := 0; i < len(items); i++ {
			for j := i + 1; j < len(items); j++ {
				a, b := items[i], items[j]
				inter := overlapArea(a.box, b.box)
				small, large := a, b
				if small.box.area() > large.box.area() {
					small, large = b, a
				}
				share := inter / small.box.area()
				if share < minOverlap || (share >= insidePanel && large.filled) {
					continue
				}
				out = append(out, qFinding{s.n, fmt.Sprintf("%s %q and %s %q overlap (%.0f%% of the smaller)", a.kind, a.name, b.kind, b.name, share*100)})
			}
		}
	}
	return out
}

const (
	minTitleRatio    = 1.4 // the title is at least this much larger than the body text
	maxSizesPerSlide = 4   // different font sizes on one slide
	maxSameLayout    = 2   // slides in a row that may be built the same way
	minLayoutKinds   = 3   // different ways of building a slide in a deck of eight or more
)

// slideSignature says how a slide is built, ignoring what it says.
func slideSignature(s qSlide) string {
	counts := map[string]int{}
	for _, sh := range s.shapes {
		if !sh.hasBox || sh.isChrome() || sh.isTitle() || sh.Kind == "picture" {
			continue
		}
		if sh.Kind == "shape" && sh.text() == "" {
			continue
		}
		counts[sh.Kind]++
	}
	if len(s.pics) > 0 {
		counts["picture"] = len(s.pics)
	}
	parts := []string{"bg:" + s.bg + fmt.Sprint(s.bgGrad != nil, s.bgPicture)}
	for k, n := range counts {
		parts = append(parts, fmt.Sprintf("%s:%d", k, n))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// bodyRuns are the text runs of a slide that are neither the title nor chrome, with their length as weight.
func bodySizes(s qSlide) (sizes map[float64]int, total int) {
	sizes = map[float64]int{}
	for _, sh := range s.shapes {
		if sh.isTitle() || sh.isChrome() {
			continue
		}
		for _, p := range sh.Paras {
			for _, r := range p.Runs {
				if n := len([]rune(r.Text)); n > 0 && r.SizePt > 0 {
					sizes[r.SizePt] += n
					total += n
				}
			}
		}
	}
	return sizes, total
}

// weightedMedian is the size below which half of the characters are set.
func weightedMedian(sizes map[float64]int, total int) float64 {
	var keys []float64
	for k := range sizes {
		keys = append(keys, k)
	}
	sort.Float64s(keys)
	seen := 0
	for _, k := range keys {
		seen += sizes[k]
		if seen*2 >= total {
			return k
		}
	}
	return 0
}

func titleSize(s qSlide) float64 {
	var best float64
	for _, sh := range s.shapes {
		if !sh.isTitle() {
			continue
		}
		for _, p := range sh.Paras {
			for _, r := range p.Runs {
				best = max(best, r.SizePt)
			}
		}
	}
	return best
}

// hierarchyProblems is an approximation of "the levels are clear and the slides vary": the title is larger than the
// body, a slide does not use many sizes, and consecutive slides are not all built alike. Cover, section and closing
// slides, which have no body, are not judged on the first two.
func hierarchyProblems(d *qDeck) []qFinding {
	var out []qFinding
	for _, s := range d.slides {
		sizes, total := bodySizes(s)
		title := titleSize(s)
		if total == 0 || title == 0 {
			continue
		}
		if med := weightedMedian(sizes, total); med > 0 && title < med*minTitleRatio {
			out = append(out, qFinding{s.n, fmt.Sprintf("the title is %.0f pt and the body text %.0f pt: less than %.1f times larger", title, med, minTitleRatio)})
		}
		if len(sizes) > maxSizesPerSlide {
			out = append(out, qFinding{s.n, fmt.Sprintf("%d different font sizes on one slide, at most %d", len(sizes), maxSizesPerSlide)})
		}
	}
	var sigs []string
	kinds := map[string]bool{}
	for _, s := range d.slides {
		sigs = append(sigs, slideSignature(s))
		kinds[sigs[len(sigs)-1]] = true
	}
	run := 1
	for i := 1; i < len(sigs); i++ {
		if sigs[i] == sigs[i-1] {
			run++
		} else {
			run = 1
		}
		if run == maxSameLayout+1 {
			out = append(out, qFinding{d.slides[i].n, fmt.Sprintf("slides %d to %d (and maybe more) are built the same way (%s), at most %d in a row", d.slides[i].n-maxSameLayout, d.slides[i].n, sigs[i], maxSameLayout)})
		}
	}
	if len(d.slides) >= 8 && len(kinds) < minLayoutKinds {
		out = append(out, qFinding{0, fmt.Sprintf("only %d different slide constructions in %d slides, at least %d", len(kinds), len(d.slides), minLayoutKinds)})
	}
	return out
}
