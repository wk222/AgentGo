package officedoc

import (
	"math"
	"testing"
)

func TestLerpHexAndGradColor(t *testing.T) {
	if got := lerpHex("#000000", "#FFFFFF", 0.5); got != "#808080" {
		t.Errorf("halfway from black to white = %s", got)
	}
	if got := lerpHex("112233", "#112233", 0.9); got != "#112233" {
		t.Errorf("same colour either way, with or without the hash: %s", got)
	}
	stops := []gradStop{{1, "#FFFFFF"}, {0, "#000000"}} // out of order on purpose
	for _, c := range []struct {
		t    float64
		want string
	}{{-1, "#000000"}, {0, "#000000"}, {0.5, "#808080"}, {1, "#FFFFFF"}, {2, "#FFFFFF"}} {
		if got := gradColor(stops, c.t); got != c.want {
			t.Errorf("gradColor(%v) = %s, want %s", c.t, got, c.want)
		}
	}
	three := []gradStop{{0, "#000000"}, {0.5, "#FF0000"}, {1, "#FFFFFF"}}
	if got := gradColor(three, 0.5); got != "#FF0000" {
		t.Errorf("a stop in the middle is exact: %s", got)
	}
	if got := gradColor(nil, 0.5); got != "" {
		t.Errorf("no stops, no colour: %q", got)
	}
}

func TestGradientBehindFollowsTheDirectionAndTheTextBox(t *testing.T) {
	stops := []gradStop{{0, "#000000"}, {1, "#FFFFFF"}}
	page := qBox{0, 0, 1000, 500}
	has := func(cs []string, c string) bool {
		for _, x := range cs {
			if x == c {
				return true
			}
		}
		return false
	}
	// Left to right: text at the left end sees only the dark end, text across the page sees both ends.
	left := gradientBehind(stops, false, 0, page, qBox{10, 100, 100, 50})
	if worst, _ := worstContrast("#FFFFFF", left); worst < 15 {
		t.Errorf("white text at the dark end of a horizontal gradient: %.1f:1 over %q", worst, left)
	}
	across := gradientBehind(stops, false, 0, page, qBox{0, 100, 1000, 50})
	if !has(across, "#000000") || !has(across, "#FFFFFF") {
		t.Errorf("text across the page sees both ends: %q", across)
	}
	// Top to bottom (90 degrees): a text box in a band at the top sees one colour all along its width.
	top := gradientBehind(stops, false, 90, page, qBox{0, 0, 1000, 10})
	if worst, _ := worstContrast("#FFFFFF", top); worst < 15 {
		t.Errorf("a band at the top of a vertical gradient is dark: %.1f:1 over %q", worst, top)
	}
	// The diagonal puts the opposite corners at the two ends.
	diag := gradientBehind(stops, false, math.Atan2(500, 1000)*180/math.Pi, page, page)
	if !has(diag, "#000000") || !has(diag, "#FFFFFF") {
		t.Errorf("the whole page on a diagonal sees both ends: %q", diag)
	}
	// Radial gives every stop, whatever the text box.
	if rad := gradientBehind(stops, true, 0, page, qBox{10, 10, 5, 5}); len(rad) != 2 {
		t.Errorf("radial gives every stop: %q", rad)
	}
	if bad := gradientBehind(stops, false, 0, qBox{}, qBox{}); len(bad) != 2 {
		t.Errorf("an empty gradient box falls back to every stop: %q", bad)
	}
}

func TestWorstContrastNamesTheBackgroundItIsWorstOn(t *testing.T) {
	got, on := worstContrast("#FFFFFF", []string{"#000000", "#F0F0F0", "#202020"})
	if on != "#F0F0F0" || got > 1.2 {
		t.Errorf("worst = %.2f on %s", got, on)
	}
}

func solidShape(fill string, alpha float64, b qBox) qShape {
	return qShape{pptxShapeStyle: pptxShapeStyle{Fill: fill, fillAlpha: alpha}, box: b, hasBox: true}
}

// behind answers what colours the text of a shape sits on, layer by layer.
func TestBehindReadsTheLayersUnderAText(t *testing.T) {
	page := qBox{0, 0, 10, 6}
	card := qBox{1, 1, 4, 3}
	text := qBox{1.5, 1.5, 2, 0.5}
	label := func(extra ...qShape) qSlide {
		return qSlide{bg: "#000000", shapes: append(extra, qShape{box: text, hasBox: true})}
	}
	for _, c := range []struct {
		name   string
		slide  qSlide
		want   []string
		wantOK bool
	}{
		{"the page colour when nothing is under the text", label(), []string{"#000000"}, true},
		{"a solid card over the page", label(solidShape("#FF8F1F", 0, card)), []string{"#FF8F1F"}, true},
		{"the smallest of two cards that hold the text", label(solidShape("#112233", 0, page), solidShape("#FF8F1F", 0, card)), []string{"#FF8F1F"}, true},
		{"a shape smaller than the text is not behind it", label(solidShape("#FF0000", 0, qBox{2.4, 1.7, 0.2, 0.1})), []string{"#000000"}, true},
		{"a card that does not hold the text centre is ignored", label(solidShape("#FF8F1F", 0, qBox{6, 1, 2, 2})), []string{"#000000"}, true},
		{"a translucent card blends over the page", label(solidShape("#FFFFFF", 0.5, card)), []string{"#808080"}, true},
		{"two translucent layers blend one over the other", label(solidShape("#FFFFFF", 0.5, page), solidShape("#000000", 0.5, card)), []string{"#404040"}, true},
	} {
		got, ok := c.slide.behind(len(c.slide.shapes) - 1)
		if ok != c.wantOK || len(got) != len(c.want) || (ok && got[0] != c.want[0]) {
			t.Errorf("%s: got %q %v, want %q", c.name, got, ok, c.want)
		}
	}
	grad := qShape{pptxShapeStyle: pptxShapeStyle{grad: &qGrad{stops: []gradStop{{0, "#000000"}, {1, "#FFFFFF"}}}}, box: page, hasBox: true}
	s := label(grad)
	if got, ok := s.behind(1); !ok || len(got) != 5 {
		t.Errorf("a gradient gives its sampled colours: %q %v", got, ok)
	}
	// A picture under the text, or a page that has no single colour: the colour is not known, not guessed.
	withPic := label()
	withPic.pics = []qPic{{box: card, hasBox: true}}
	withPic.shapes[0].box = text
	if _, ok := withPic.behind(0); ok {
		t.Error("text over a picture has no known background")
	}
	noBg := label()
	noBg.bg = ""
	if _, ok := noBg.behind(0); ok {
		t.Error("a page with no single colour has no known background")
	}
	// A solid card on top of a picture hides it.
	cardOverPic := label(solidShape("#FF8F1F", 0, qBox{1.2, 1.2, 3, 2}))
	cardOverPic.pics = []qPic{{box: card, hasBox: true}}
	if got, ok := cardOverPic.behind(1); !ok || got[0] != "#FF8F1F" {
		t.Errorf("a smaller solid card over a picture is what the text sits on: %q %v", got, ok)
	}
}

// The writer's reading of a background: solid, gradient, or unknown (translucent stop, picture, nothing).
func TestBackingOfReadsTheShapeBehindAText(t *testing.T) {
	text := &scNode{kind: "text", x: 1, y: 1, w: 2, h: 0.5}
	rect := func(p svgPaint) *scNode { return &scNode{kind: "rect", x: 0, y: 0, w: 10, h: 6, fill: p} }
	ramp := func(alpha float64) svgPaint {
		return svgPaint{alpha: 1, grad: &svgGrad{x2: 1, stops: []svgStop{{0, "000000", 1}, {1, "FFFFFF", alpha}}}}
	}
	if got := backingOf(text, []*scNode{rect(solidPaint("112233"))}); len(got) != 1 || got[0] != "112233" {
		t.Errorf("solid: %q", got)
	}
	if got := backingOf(text, nil); got != nil {
		t.Errorf("nothing behind: %q", got)
	}
	if got := backingOf(text, []*scNode{rect(ramp(1))}); len(got) != 5 || got[0] != "#191919" {
		t.Errorf("gradient: %q", got)
	}
	if got := backingOf(text, []*scNode{rect(ramp(0.5))}); got != nil {
		t.Errorf("a gradient with a translucent stop is not judged: %q", got)
	}
	if got := backingOf(text, []*scNode{rect(svgPaint{none: true, alpha: 1})}); got != nil {
		t.Errorf("an unfilled shape paints nothing: %q", got)
	}
}
