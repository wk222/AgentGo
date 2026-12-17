package computeruse

import (
	"bytes"
	"fmt"
	"image"
	"math"
)

// Verdicts of Effect. They say what the screen shows, not whether the action
// was the right one: a click on the wrong button is "changed" too.
const (
	EffectChanged      = "changed"           // a real part of the screen is different
	EffectSmallChange  = "small_change"      // only a few pixels differ: a caret, a clock or a hover, not necessarily the action
	EffectNoVisibleDif = "no_visible_change" // the screen is identical before and after
	EffectUnverifiable = "unverifiable"      // there was no usable "before" picture to compare with
)

const (
	// diffTolerance is the largest per-channel difference still treated as the
	// same colour (animated gradients, video noise).
	diffTolerance = 8
	// smallChangeShare is the share of the screen below which a change is
	// reported as small (about 400 pixels on a 1080p display).
	smallChangeShare = 0.0002
)

// Rect is a region in pixels of the screenshot the model is looking at.
type Rect struct {
	X1 int `json:"x1"`
	Y1 int `json:"y1"`
	X2 int `json:"x2"`
	Y2 int `json:"y2"`
}

// Effect is what an input action did to the screen, measured by comparing the
// display just before the input with the display after it settled.
type Effect struct {
	Verdict string  `json:"verdict"`
	Percent float64 `json:"changed_percent,omitempty"` // share of display pixels that differ
	Region  *Rect   `json:"region,omitempty"`          // bounding box of the difference, in screenshot pixels
}

// measureEffect compares two captures of the display. before may be nil.
func measureEffect(before, after *image.RGBA, f frame) *Effect {
	if before == nil || after == nil || before.Bounds() != after.Bounds() {
		return &Effect{Verdict: EffectUnverifiable}
	}
	n, box := diffRGBA(before, after)
	if n == 0 {
		return &Effect{Verdict: EffectNoVisibleDif}
	}
	total := before.Bounds().Dx() * before.Bounds().Dy()
	share := float64(n) / float64(total)
	e := &Effect{Verdict: EffectChanged, Percent: math.Round(share*10000) / 100, Region: f.rectToImage(box)}
	if share < smallChangeShare {
		e.Verdict = EffectSmallChange
	}
	return e
}

// diffRGBA counts the pixels whose colour differs by more than diffTolerance
// and returns their bounding box. Identical rows are skipped with one compare.
func diffRGBA(a, b *image.RGBA) (int, image.Rectangle) {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	var count int
	box := image.Rectangle{Min: image.Pt(w, h)}
	for y := 0; y < h; y++ {
		ra := a.Pix[y*a.Stride : y*a.Stride+4*w]
		rb := b.Pix[y*b.Stride : y*b.Stride+4*w]
		if bytes.Equal(ra, rb) {
			continue
		}
		for x := 0; x < w; x++ {
			i := 4 * x
			if absDiff(ra[i], rb[i]) > diffTolerance || absDiff(ra[i+1], rb[i+1]) > diffTolerance || absDiff(ra[i+2], rb[i+2]) > diffTolerance {
				count++
				box.Min.X, box.Min.Y = min(box.Min.X, x), min(box.Min.Y, y)
				box.Max.X, box.Max.Y = max(box.Max.X, x+1), max(box.Max.Y, y+1)
			}
		}
	}
	return count, box
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// rectToImage maps a physical-screen rectangle to screenshot pixels, widening
// outwards so the box always contains the change.
func (f frame) rectToImage(r image.Rectangle) *Rect {
	kx, ky := float64(f.imgW)/float64(f.screenW), float64(f.imgH)/float64(f.screenH)
	return &Rect{
		X1: int(math.Floor(float64(r.Min.X) * kx)), Y1: int(math.Floor(float64(r.Min.Y) * ky)),
		X2: min(f.imgW, int(math.Ceil(float64(r.Max.X)*kx))), Y2: min(f.imgH, int(math.Ceil(float64(r.Max.Y)*ky))),
	}
}

// line is the sentence the model reads.
func (e *Effect) line() string {
	switch e.Verdict {
	case EffectChanged:
		return fmt.Sprintf("Effect: the screen changed (%.2f%% of pixels, region (%d,%d)-(%d,%d) in the screenshot below).", e.Percent, e.Region.X1, e.Region.Y1, e.Region.X2, e.Region.Y2)
	case EffectSmallChange:
		return fmt.Sprintf("Effect: only a small area changed (region (%d,%d)-(%d,%d)); that may be a caret, clock or hover rather than the result of the action, so check the screenshot.", e.Region.X1, e.Region.Y1, e.Region.X2, e.Region.Y2)
	case EffectNoVisibleDif:
		return "Effect: the screen is identical to before the action. It may have had no effect or may need more time; look at a fresh screenshot before repeating it, and do not repeat blindly (a repeated click can submit twice)."
	}
	return "Effect: could not be measured (no picture of the screen from before the action)."
}
