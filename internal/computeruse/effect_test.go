package computeruse

import (
	"context"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"
)

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func paint(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

var (
	grey  = color.RGBA{0x40, 0x40, 0x40, 0xFF}
	white = color.RGBA{0xF0, 0xF0, 0xF0, 0xFF}
)

func TestMeasureEffectVerdicts(t *testing.T) {
	f := newFrame(1000, 500) // no scaling: the canvas is larger than the display
	base := solid(1000, 500, grey)

	t.Run("identical", func(t *testing.T) {
		e := measureEffect(base, solid(1000, 500, grey), f)
		if e.Verdict != EffectNoVisibleDif || e.Region != nil {
			t.Fatalf("got %+v", e)
		}
	})
	t.Run("below tolerance is the same colour", func(t *testing.T) {
		near := solid(1000, 500, color.RGBA{0x40 + diffTolerance, 0x40, 0x40, 0xFF})
		if e := measureEffect(base, near, f); e.Verdict != EffectNoVisibleDif {
			t.Fatalf("got %+v", e)
		}
	})
	t.Run("a window opening is a change with its box", func(t *testing.T) {
		after := solid(1000, 500, grey)
		paint(after, image.Rect(100, 50, 600, 350), white)
		e := measureEffect(base, after, f)
		if e.Verdict != EffectChanged || *e.Region != (Rect{100, 50, 600, 350}) {
			t.Fatalf("got %+v region=%+v", e, e.Region)
		}
		if e.Percent != 30 { // 500*300 of 1000*500
			t.Fatalf("percent = %v, want 30", e.Percent)
		}
	})
	t.Run("a caret is only a small change", func(t *testing.T) {
		after := solid(1000, 500, grey)
		paint(after, image.Rect(10, 10, 12, 26), white) // 2x16 px
		if e := measureEffect(base, after, f); e.Verdict != EffectSmallChange {
			t.Fatalf("got %+v", e)
		}
	})
	t.Run("no before picture", func(t *testing.T) {
		if e := measureEffect(nil, base, f); e.Verdict != EffectUnverifiable {
			t.Fatalf("got %+v", e)
		}
		if e := measureEffect(solid(10, 10, grey), base, f); e.Verdict != EffectUnverifiable {
			t.Fatalf("a display that changed size is not comparable: %+v", e)
		}
	})
}

func TestRegionIsTheLargestAreaNotEverythingThatMoved(t *testing.T) {
	f := newFrame(1000, 500)
	before := solid(1000, 500, grey)
	after := solid(1000, 500, grey)
	paint(after, image.Rect(100, 100, 300, 200), white) // what the action did
	paint(after, image.Rect(940, 470, 980, 490), white) // a clock in the corner
	e := measureEffect(before, after, f)
	if e.Verdict != EffectChanged || *e.Region != (Rect{100, 100, 300, 200}) || e.Clusters != 2 {
		t.Fatalf("got %+v region=%+v", e, e.Region)
	}
	if !strings.Contains(e.line(), "2 separate areas") {
		t.Fatalf("the model is not told another area changed: %s", e.line())
	}
}

func TestWordsOfOneLineAreOneArea(t *testing.T) {
	f := newFrame(1000, 500)
	before := solid(1000, 500, grey)
	after := solid(1000, 500, grey)
	paint(after, image.Rect(20, 20, 60, 34), white)
	paint(after, image.Rect(80, 20, 120, 34), white) // a gap wider than one tile
	e := measureEffect(before, after, f)
	if e.Clusters != 1 || *e.Region != (Rect{20, 20, 120, 34}) {
		t.Fatalf("got %+v region=%+v", e, e.Region)
	}
}

func TestEffectRegionIsInScreenshotPixels(t *testing.T) {
	f := newFrame(2912, 1680) // the canvas halves it: 1456x840
	before := solid(2912, 1680, grey)
	after := solid(2912, 1680, grey)
	paint(after, image.Rect(200, 100, 600, 300), white)
	e := measureEffect(before, after, f)
	if *e.Region != (Rect{100, 50, 300, 150}) {
		t.Fatalf("region = %+v, want 100,50-300,150", *e.Region)
	}
}

// flipSub changes what it shows after the first input, like a real app reacting.
type flipSub struct {
	*fakeSub
	mu      sync.Mutex
	clicked bool
	react   bool
}

func (s *flipSub) Capture() (*image.RGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	img := solid(s.w, s.h, grey)
	if s.clicked && s.react {
		paint(img, image.Rect(0, 0, s.w/2, s.h/2), white)
	}
	return img, nil
}

func (s *flipSub) Click(b string, x, y float64, n int) error {
	s.mu.Lock()
	s.clicked = true
	s.mu.Unlock()
	return s.fakeSub.Click(b, x, y, n)
}

func TestClickReportsItsEffect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		react   bool
		verdict string
		want    string
	}{
		{"app reacts", true, EffectChanged, "the screen changed"},
		{"nothing happens", false, EffectNoVisibleDif, "identical to before"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCtl(&flipSub{fakeSub: newFake(800, 400), react: tc.react})
			if _, err := c.Do(context.Background(), Request{Action: "screenshot"}); err != nil {
				t.Fatal(err)
			}
			res, err := c.Do(context.Background(), Request{Action: "click", X: fp(10), Y: fp(10)})
			if err != nil {
				t.Fatal(err)
			}
			if res.Effect == nil || res.Effect.Verdict != tc.verdict {
				t.Fatalf("effect = %+v, want %s", res.Effect, tc.verdict)
			}
			if !strings.Contains(res.Text, tc.want) {
				t.Fatalf("the model must be told: %q lacks %q", res.Text, tc.want)
			}
		})
	}
}

func TestLookingActionsHaveNoEffect(t *testing.T) {
	c := newCtl(newFake(800, 400))
	res, err := c.Do(context.Background(), Request{Action: "screenshot"})
	if err != nil || res.Effect != nil {
		t.Fatalf("screenshot: err=%v effect=%+v", err, res.Effect)
	}
}
