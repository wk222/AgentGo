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
	Region  *Rect   `json:"region,omitempty"`          // bounding box of the largest changed area, in screenshot pixels
	// Clusters is how many separate areas changed; more than one means something besides the action (a clock, an
	// animation) changed too.
	Clusters int `json:"clusters,omitempty"`
	// Window is set when the comparison was of one window's own picture (a ui_ action that names a window), so a
	// window covered by others is still judged on what it shows. Region is then in that picture's pixels.
	Window string `json:"window,omitempty"`
}

// beforeShot is the picture an input action is measured against: the display,
// or one window's own picture when the action addresses a window.
type beforeShot struct {
	img    *image.RGBA // nil when it could not be captured
	window string      // the title fragment the action named; empty for the display
}

// windowFrame is the scaling renderZoom applies to a window picture, as a frame
// so a region found in the raw picture can be given in the pixels the model saw.
func windowFrame(w, h int) frame {
	f := frame{screenW: w, screenH: h, imgW: w, imgH: h}
	if long := max(w, h); long > MaxZoomEdge {
		s := float64(MaxZoomEdge) / float64(long)
		f.imgW, f.imgH = max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
	}
	return f
}

// measureWindowEffect is measureEffect over two pictures of the same window.
func measureWindowEffect(before, after *image.RGBA, title string) *Effect {
	if after == nil {
		return &Effect{Verdict: EffectUnverifiable, Window: title}
	}
	e := measureEffect(before, after, windowFrame(after.Bounds().Dx(), after.Bounds().Dy()))
	e.Window = title
	return e
}

// measureEffect compares two captures of the display. before may be nil.
func measureEffect(before, after *image.RGBA, f frame) *Effect {
	if before == nil || after == nil || before.Bounds() != after.Bounds() {
		return &Effect{Verdict: EffectUnverifiable}
	}
	n, grid := diffRGBA(before, after)
	if n == 0 {
		return &Effect{Verdict: EffectNoVisibleDif}
	}
	total := before.Bounds().Dx() * before.Bounds().Dy()
	share := float64(n) / float64(total)
	box, clusters := mainCluster(grid)
	e := &Effect{Verdict: EffectChanged, Percent: math.Round(share*10000) / 100, Region: f.rectToImage(box), Clusters: clusters}
	if share < smallChangeShare {
		e.Verdict = EffectSmallChange
	}
	return e
}

// tileSize is the side, in display pixels, of the cells changed pixels are
// grouped into before areas are told apart.
const tileSize = 16

// clusterGap is how many empty tiles still join two changed tiles into one
// area, so the words of a line of text count as one change.
const clusterGap = 2

// minClusterPixels is the weight below which an area is not counted as a
// separate change (a stray pixel).
const minClusterPixels = 8

// tile is the changed pixels inside one cell: how many and their bounding box.
type tile struct {
	n   int
	box image.Rectangle
}

type tileGrid struct {
	w, h  int // in tiles
	cells []tile
}

// diffRGBA counts the pixels whose colour differs by more than diffTolerance
// and groups them by cell. Identical rows are skipped with one compare.
func diffRGBA(a, b *image.RGBA) (int, tileGrid) {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	g := tileGrid{w: (w + tileSize - 1) / tileSize, h: (h + tileSize - 1) / tileSize}
	g.cells = make([]tile, g.w*g.h)
	var count int
	for y := 0; y < h; y++ {
		ra := a.Pix[y*a.Stride : y*a.Stride+4*w]
		rb := b.Pix[y*b.Stride : y*b.Stride+4*w]
		if bytes.Equal(ra, rb) {
			continue
		}
		for x := 0; x < w; x++ {
			i := 4 * x
			if absDiff(ra[i], rb[i]) <= diffTolerance && absDiff(ra[i+1], rb[i+1]) <= diffTolerance && absDiff(ra[i+2], rb[i+2]) <= diffTolerance {
				continue
			}
			count++
			c := &g.cells[(y/tileSize)*g.w+x/tileSize]
			px := image.Rect(x, y, x+1, y+1)
			if c.n == 0 {
				c.box = px
			} else {
				c.box = c.box.Union(px)
			}
			c.n++
		}
	}
	return count, g
}

// mainCluster joins nearby changed cells into areas and returns the bounding
// box of the heaviest one (the change the action most likely caused; a clock
// or a spinner elsewhere does not stretch it) and how many areas changed.
func mainCluster(g tileGrid) (image.Rectangle, int) {
	seen := make([]bool, len(g.cells))
	var best image.Rectangle
	bestN, areas := 0, 0
	for start := range g.cells {
		if g.cells[start].n == 0 || seen[start] {
			continue
		}
		var box image.Rectangle
		n := 0
		stack := []int{start}
		seen[start] = true
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			c := g.cells[i]
			if n == 0 {
				box = c.box
			} else {
				box = box.Union(c.box)
			}
			n += c.n
			cx, cy := i%g.w, i/g.w
			for y := max(0, cy-clusterGap-1); y <= min(g.h-1, cy+clusterGap+1); y++ {
				for x := max(0, cx-clusterGap-1); x <= min(g.w-1, cx+clusterGap+1); x++ {
					if j := y*g.w + x; g.cells[j].n > 0 && !seen[j] {
						seen[j] = true
						stack = append(stack, j)
					}
				}
			}
		}
		if n >= minClusterPixels {
			areas++
		}
		if n > bestN {
			best, bestN = box, n
		}
	}
	return best, max(areas, 1)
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
	what, where := "the screen", "the screenshot below"
	if e.Window != "" {
		what, where = fmt.Sprintf("the window %q", e.Window), fmt.Sprintf("a screenshot with window=%q", e.Window)
	}
	switch e.Verdict {
	case EffectChanged:
		more := ""
		if e.Clusters > 1 {
			more = fmt.Sprintf("; %d separate areas changed and this is the largest", e.Clusters)
		}
		return fmt.Sprintf("Effect: %s changed (%.2f%% of pixels, region (%d,%d)-(%d,%d) in %s%s).", what, e.Percent, e.Region.X1, e.Region.Y1, e.Region.X2, e.Region.Y2, where, more)
	case EffectSmallChange:
		return fmt.Sprintf("Effect: only a small area of %s changed (region (%d,%d)-(%d,%d) in %s); that may be a caret, clock or hover rather than the result of the action, so check the screenshot.", what, e.Region.X1, e.Region.Y1, e.Region.X2, e.Region.Y2, where)
	case EffectNoVisibleDif:
		return fmt.Sprintf("Effect: %s is identical to before the action. It may have had no effect or may need more time; look at a fresh screenshot before repeating it, and do not repeat blindly (a repeated click can submit twice).", what)
	}
	return fmt.Sprintf("Effect: could not be measured (no picture of %s from before or after the action).", what)
}
