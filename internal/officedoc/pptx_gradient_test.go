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
		name  string
		slide qSlide
		want  []string
	}{
		{"the page colour when nothing is under the text", label(), []string{"#000000"}},
		{"a solid card over the page", label(solidShape("#FF8F1F", 0, card)), []string{"#FF8F1F"}},
		{"the smallest of two cards that hold the text", label(solidShape("#112233", 0, page), solidShape("#FF8F1F", 0, card)), []string{"#FF8F1F"}},
		{"a shape smaller than the text is not behind it", label(solidShape("#FF0000", 0, qBox{2.4, 1.7, 0.2, 0.1})), []string{"#000000"}},
		{"a card that does not hold the text centre is ignored", label(solidShape("#FF8F1F", 0, qBox{6, 1, 2, 2})), []string{"#000000"}},
		{"a translucent card blends over the page", label(solidShape("#FFFFFF", 0.5, card)), []string{"#808080"}},
		{"two translucent layers blend one over the other", label(solidShape("#FFFFFF", 0.5, page), solidShape("#000000", 0.5, card)), []string{"#404040"}},
	} {
		got, why := c.slide.behind(len(c.slide.shapes) - 1)
		if why != "" || len(got) != len(c.want) || got[0] != c.want[0] {
			t.Errorf("%s: got %q (%s), want %q", c.name, got, why, c.want)
		}
	}
	grad := qShape{pptxShapeStyle: pptxShapeStyle{grad: &qGrad{stops: []gradStop{{0, "#000000"}, {1, "#FFFFFF"}}}}, box: page, hasBox: true}
	if got, why := label(grad).behind(1); why != "" || len(got) != 5 {
		t.Errorf("a gradient gives its sampled colours: %q %s", got, why)
	}
	// A picture under the text, or a page that has no single colour: the colour is not known, not guessed, and the
	// reason is told.
	withPic := label()
	withPic.pics = []qPic{{box: card, hasBox: true}}
	if got, why := withPic.behind(0); why != underPicture || got != nil {
		t.Errorf("text over a picture: %q %q", got, why)
	}
	noBg := label()
	noBg.bg = ""
	if _, why := noBg.behind(0); why != underUnreadable {
		t.Errorf("a page nobody could read: %q", why)
	}
	photoBg := label()
	photoBg.bg, photoBg.bgPicture = "", true
	if _, why := photoBg.behind(0); why != underPagePhoto {
		t.Errorf("a page with a picture for background: %q", why)
	}
	// A solid card on top of a picture hides it.
	cardOverPic := label(solidShape("#FF8F1F", 0, qBox{1.2, 1.2, 3, 2}))
	cardOverPic.pics = []qPic{{box: card, hasBox: true}}
	if got, why := cardOverPic.behind(1); why != "" || got[0] != "#FF8F1F" {
		t.Errorf("a smaller solid card over a picture is what the text sits on: %q %s", got, why)
	}
	// A page that is a gradient is the bottom layer: text on the dark end reads dark, a translucent card over it blends
	// with the gradient under the card.
	ramp := []gradStop{{0, "#000000"}, {1, "#FFFFFF"}}
	onPage := func(g *qGrad, extra ...qShape) qSlide {
		s := label(extra...)
		s.bg, s.bgGrad, s.page = "", g, page
		return s
	}
	darkEnd := qSlide{page: page, bgGrad: &qGrad{stops: ramp}, shapes: []qShape{{box: qBox{0.1, 1, 2, 0.5}, hasBox: true}}}
	if got, why := darkEnd.behind(0); why != "" || len(got) != 5 || bestOf(got) > 0.2 {
		t.Errorf("text at the dark end of a page gradient: %q %s", got, why)
	}
	both := onPage(&qGrad{stops: ramp})
	both.shapes[0].box = qBox{0, 1, 10, 0.5}
	if got, _ := both.behind(0); !(worstOf(got) < 0.1 && bestOf(got) > 0.9) {
		t.Errorf("text across a page gradient sees both ends: %q", got)
	}
	glass, _ := onPage(&qGrad{stops: ramp}, solidShape("#FFFFFF", 0.5, qBox{0, 0, 3, 3})).behind(1)
	if len(glass) != 5 || worstOf(glass) < 0.2 {
		t.Errorf("glass over the dark end of a page gradient is mid grey at least: %q", glass)
	}
}

func worstOf(cs []string) float64 {
	low := math.MaxFloat64
	for _, c := range cs {
		low = math.Min(low, luminance(c))
	}
	return low
}

func bestOf(cs []string) float64 {
	high := 0.0
	for _, c := range cs {
		high = math.Max(high, luminance(c))
	}
	return high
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
	// A translucent panel makes the colour it makes over what lies under it; over nothing, or a picture, it is not known.
	glass := &scNode{kind: "rect", x: 0.5, y: 0.5, w: 5, h: 3, fill: svgPaint{rgb: "FFFFFF", alpha: 0.5}}
	if got := backingOf(text, []*scNode{rect(solidPaint("000000")), glass}); len(got) != 1 || got[0] != "#808080" {
		t.Errorf("half white over black: %q", got)
	}
	if got := backingOf(text, []*scNode{rect(ramp(1)), glass}); len(got) != 5 {
		t.Errorf("half white over a gradient keeps its samples: %q", got)
	}
	if got := backingOf(text, []*scNode{glass}); got != nil {
		t.Errorf("a translucent panel over nothing is not known: %q", got)
	}
	picture := &scNode{kind: "image", x: 0, y: 0, w: 10, h: 6}
	if got := backingOf(text, []*scNode{picture}); got != nil {
		t.Errorf("a picture is not a colour: %q", got)
	}
	if got := backingOf(text, []*scNode{picture, glass}); got != nil {
		t.Errorf("a translucent panel over a picture is not known: %q", got)
	}
	if got := backingOf(text, []*scNode{rect(svgPaint{none: true, alpha: 1})}); got != nil {
		t.Errorf("an unfilled shape paints nothing: %q", got)
	}
}
