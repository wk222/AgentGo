package officedoc

import (
	"fmt"
	"math"
)

const (
	// maxAspectError is how far the shown picture may differ from the proportions of the part of the source it shows.
	maxAspectError = 0.02
	// maxTextOverPicture is how much of a picture text may cover.
	maxTextOverPicture = 0.05
)

// imageProblems finds pictures that are stretched or squashed and pictures that text sits on.
func imageProblems(d *qDeck) []qFinding {
	var out []qFinding
	for _, s := range d.slides {
		for _, p := range s.pics {
			if p.grouped || !p.hasBox || p.srcW == 0 {
				d.unmeasured++
				continue
			}
			visW := float64(p.srcW) * (1 - p.l - p.r)
			visH := float64(p.srcH) * (1 - p.t - p.b)
			if visW <= 0 || visH <= 0 {
				out = append(out, qFinding{s.n, fmt.Sprintf("picture %q crops away all of its source", p.name)})
				continue
			}
			shown, source := p.box.w/p.box.h, visW/visH
			if e := math.Abs(shown/source - 1); e > maxAspectError {
				verb := "stretched wide"
				if shown < source {
					verb = "squashed narrow"
				}
				out = append(out, qFinding{s.n, fmt.Sprintf("picture %q is %s by %.0f%% (shown %.2f:1, source %.2f:1)", p.name, verb, e*100, shown, source)})
			}
			for _, sh := range s.shapes {
				if !sh.hasBox || sh.isChrome() || sh.text() == "" {
					continue
				}
				if cover := overlapArea(p.box, sh.box) / p.box.area(); cover > maxTextOverPicture {
					out = append(out, qFinding{s.n, fmt.Sprintf("text %q covers %.0f%% of picture %q", clipText(sh.text(), 14), cover*100, p.name)})
				}
			}
		}
	}
	return out
}
