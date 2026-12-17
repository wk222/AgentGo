package officedoc

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	autoChecks["image_crop_distortion"] = qualityCheck(imageProblems, "no pictures")
	autoChecks["color_harmony"] = qualityCheck(colorProblems, "")
	autoChecks["visual_overlap"] = qualityCheck(overlapProblems, "")
	autoChecks["visual_hierarchy"] = qualityCheck(hierarchyProblems, "")
	autoChecks["visual_blank"] = blankCheck
}

// deck reads the package of the deck once.
func (r *deckRun) deck() (*qDeck, error) {
	if r.quality == nil {
		d, err := analyzeDeck(r.data)
		if err != nil {
			return nil, err
		}
		r.quality = d
	}
	r.quality.unmeasured = 0
	return r.quality, nil
}

// qualityCheck runs a check on the package of the deck. A deck is passed when the check finds nothing; what it
// could not measure (grouped pictures, text on a gradient) is said in the detail, not counted as a pass or a fail.
func qualityCheck(check func(*qDeck) []qFinding, noneNote string) func(*deckRun) (bool, string) {
	return func(r *deckRun) (bool, string) {
		d, err := r.deck()
		if err != nil {
			return false, err.Error()
		}
		found := check(d)
		if len(found) == 0 {
			if noneNote != "" && !d.hasPictures() {
				return true, "n/a: " + noneNote
			}
			return true, fmt.Sprintf("ok, %d things not measurable", d.unmeasured)
		}
		var msgs []string
		for _, f := range found {
			msgs = append(msgs, f.String())
		}
		return false, fmt.Sprintf("%d findings: %s", len(found), strings.Join(firstN(msgs, 3), "; "))
	}
}

// blankCheck looks at the pictures render_pptx drew: body slides need something on a fair share of the page and no
// big empty block.
func blankCheck(r *deckRun) (bool, string) {
	d, err := r.deck()
	if err != nil {
		return false, err.Error()
	}
	var found []string
	judged := 0
	for _, p := range r.render.Pages {
		if p.Slide < 1 || p.Slide > len(d.slides) || d.slides[p.Slide-1].hero() {
			continue
		}
		path := p.PNG
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.root, filepath.FromSlash(path))
		}
		f, err := os.Open(path)
		if err != nil {
			return false, err.Error()
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			return false, err.Error()
		}
		fs, ok := pageProblems(p.Slide, img)
		if ok {
			judged++
		}
		for _, q := range fs {
			found = append(found, q.String())
		}
	}
	if len(found) == 0 {
		return true, fmt.Sprintf("%d body slides judged, no findings", judged)
	}
	return false, fmt.Sprintf("%d findings in %d body slides: %s", len(found), judged, strings.Join(firstN(found, 3), "; "))
}
