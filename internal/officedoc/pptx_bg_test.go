package officedoc

import (
	"regexp"
	"strings"
	"testing"
)

const pageHead = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 720">`

const pageGrads = `<defs>` +
	`<linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0A0A1A"/><stop offset="1" stop-color="#1A1A40"/></linearGradient>` +
	`<radialGradient id="r" cx="0.5" cy="0.5" r="0.7"><stop offset="0" stop-color="#1B2A55"/><stop offset="1" stop-color="#050510"/></radialGradient>` +
	`<linearGradient id="m" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#101820"/><stop offset="1" stop-color="#F0F0F0"/></linearGradient>` +
	`<linearGradient id="v" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#101820"/><stop offset="1" stop-color="#F0F0F0"/></linearGradient></defs>`

// gradPage is a whole svg whose first rectangle is the page, filled with the gradient fill, so it becomes the slide's own
// background and not a shape.
func gradPage(fill, body string) string {
	return pageHead + pageGrads + `<rect width="1280" height="720" fill="` + fill + `"/>` + body + `</svg>`
}

func slideXML(t *testing.T, data []byte) string {
	t.Helper()
	parts, _ := readZipParts(t, data)
	return string(parts["ppt/slides/slide2.xml"])
}

// withWhiteTextTurnedDark is the deck as a careless author would have left it: the white text coloured as dark as the
// page, with no guard to repair it.
func withWhiteTextTurnedDark(t *testing.T, data []byte) []byte {
	return mutate(t, data, func(name, body string) string {
		if name != "ppt/slides/slide2.xml" {
			return body
		}
		return strings.ReplaceAll(body, `<a:srgbClr val="FFFFFF"/>`, `<a:srgbClr val="222233"/>`)
	})
}

func measuredFindings(t *testing.T, data []byte) (findings []string, unmeasured int) {
	t.Helper()
	d, err := analyzeDeck(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range colorProblems(d) {
		findings = append(findings, f.String())
	}
	return findings, d.unmeasured
}

const pageTexts = `<text x="80" y="200" font-size="48" font-weight="bold" fill="#FFFFFF">白标题</text>` +
	`<text x="80" y="300" font-size="24" fill="#AAB4C8">浅灰蓝字</text><text x="80" y="380" font-size="24" fill="#222233">暗字</text>`

// A slide whose page is a gradient (linear or radial) is read like one with a solid page: pale text stays, dark text is
// turned light, and the checker, reading the finished file, sees the gradient too and has nothing left to flag. A deck
// with the same text left dark is flagged by the checker alone, which proves it measures the page gradient and does not
// skip it.
func TestAGradientPageIsJudgedByTheWriterAndTheChecker(t *testing.T) {
	for _, c := range []struct{ name, fill string }{{"linear", "url(#g)"}, {"radial", "url(#r)"}} {
		data, out, colours := svgPage(t, gradPage(c.fill, pageTexts))
		if !regexp.MustCompile(`<p:bg><p:bgPr><a:gradFill`).MatchString(slideXML(t, data)) {
			t.Fatalf("%s: the gradient is not the slide background:\n%s", c.name, slideXML(t, data))
		}
		if colours["白标题"] != "#FFFFFF" || colours["浅灰蓝字"] != "#AAB4C8" {
			t.Errorf("%s: readable pale text must stay: %v", c.name, colours)
		}
		if colours["暗字"] != "#FFFFFF" || len(out.Adjusted) != 1 || !strings.Contains(out.Adjusted[0], "暗字") {
			t.Errorf("%s: dark text on a dark page gradient is repaired and reported: %v %q", c.name, colours, out.Adjusted)
		}
		if found, unmeasured := measuredFindings(t, data); len(found) != 0 || unmeasured != 0 {
			t.Errorf("%s: the finished slide has findings %q or text left unmeasured (%d)", c.name, found, unmeasured)
		}
		found, unmeasured := measuredFindings(t, withWhiteTextTurnedDark(t, data))
		if unmeasured != 0 || !strings.Contains(strings.Join(found, "\n"), "#222233") {
			t.Errorf("%s: the checker must flag dark text on the page gradient: %q (unmeasured %d)", c.name, found, unmeasured)
		}
	}
}

// A translucent card on a page gradient shows the gradient through it: white text on it is fine, dark text is not.
func TestAGlassCardOnAGradientPageIsJudgedAgainstTheGradientUnderIt(t *testing.T) {
	card := `<rect x="64" y="120" width="1100" height="320" rx="20" fill="#FFFFFF" fill-opacity="0.1"/>`
	data, out, colours := svgPage(t, gradPage("url(#g)", card+`<text x="120" y="220" font-size="36" fill="#FFFFFF">玻璃卡上的白字</text>`))
	if colours["玻璃卡上的白字"] != "#FFFFFF" || len(out.Adjusted) != 0 || len(out.Warnings) != 0 {
		t.Errorf("white on glass over a dark gradient is left alone: %v %q %q", colours, out.Adjusted, out.Warnings)
	}
	if found, unmeasured := measuredFindings(t, data); len(found) != 0 || unmeasured != 0 {
		t.Errorf("checker false positive or gap: %q (unmeasured %d)", found, unmeasured)
	}
	if found, _ := measuredFindings(t, withWhiteTextTurnedDark(t, data)); len(found) != 1 || !strings.Contains(found[0], "玻璃卡上的白字") {
		t.Errorf("dark text on the glass card must be flagged: %q", found)
	}
	// The same card with dark text written by the author: the writer turns it light.
	_, out, colours = svgPage(t, gradPage("url(#g)", card+`<text x="120" y="220" font-size="36" fill="#222233">玻璃卡上的暗字</text>`))
	if colours["玻璃卡上的暗字"] != "#FFFFFF" {
		t.Errorf("dark text on glass over a dark gradient: %v %q", colours, out.Adjusted)
	}
}

// A page that runs from dark to light leaves no colour for text that crosses it, in the file as in the writer; text at
// either end is judged for that end only.
func TestTextAcrossADarkToLightPageGradientIsReportedAndFlagged(t *testing.T) {
	body := `<text x="640" y="200" font-size="48" font-weight="bold" fill="#FFFFFF" text-anchor="middle">横跨整个页面宽度的白字标题从最深一直到最浅</text>` +
		`<text x="80" y="500" font-size="32" fill="#FFFFFF">左端白字</text><text x="960" y="400" font-size="32" fill="#101820">右端深字</text>`
	data, out, colours := svgPage(t, gradPage("url(#m)", body))
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "横跨整个页面宽度的白字") || !strings.Contains(out.Warnings[0], "solid panel") {
		t.Errorf("one warning for the text that crosses: %q", out.Warnings)
	}
	if colours["左端白字"] != "#FFFFFF" || colours["右端深字"] != "#101820" || len(out.Adjusted) != 0 {
		t.Errorf("text at one end that reads there is left alone: %v %q", colours, out.Adjusted)
	}
	found, unmeasured := measuredFindings(t, data)
	all := strings.Join(found, "\n")
	if unmeasured != 0 || !strings.Contains(all, "横跨整个页面宽度的白字") || strings.Contains(all, "左端白字") || strings.Contains(all, "右端深字") {
		t.Errorf("the checker flags the crossing text and nothing else: %q (unmeasured %d)", found, unmeasured)
	}
}

// A picture for a page cannot be measured: nothing is flagged, and the review says why, once for the slide.
func TestTextOnAPictureBackgroundIsNotMeasuredAndTheReviewSaysSo(t *testing.T) {
	data, _, _ := svgPage(t, gradPage("url(#g)", pageTexts))
	photo := mutate(t, data, func(name, body string) string {
		if name != "ppt/slides/slide2.xml" {
			return body
		}
		return regexp.MustCompile(`(?s)<p:bg>.*?</p:bg>`).ReplaceAllString(body,
			`<p:bg><p:bgPr><a:blipFill><a:blip r:embed="rId99"/><a:stretch><a:fillRect/></a:stretch></a:blipFill><a:effectLst/></p:bgPr></p:bg>`)
	})
	d, err := analyzeDeck(photo)
	if err != nil {
		t.Fatal(err)
	}
	if found := colorProblems(d); len(found) != 0 {
		t.Errorf("text on a picture is not judged: %v", found)
	}
	if d.unmeasured == 0 || len(d.notMeasured) != 1 || !strings.Contains(d.notMeasured[0].Msg, "a picture background") || d.notMeasured[0].Slide != 2 {
		t.Errorf("the picture page is recorded once, with its reason: unmeasured %d, %v", d.unmeasured, d.notMeasured)
	}
	review := strings.Join(designReview(photo), "\n")
	if !strings.Contains(review, "slide 2") || !strings.Contains(review, "contrast was not measured") {
		t.Errorf("the review tells the author: %q", review)
	}
	// A deck whose pages can all be read says nothing of the kind.
	if review := strings.Join(designReview(data), "\n"); strings.Contains(review, "not measured") {
		t.Errorf("nothing was left unmeasured here: %q", review)
	}
}

// A page that is dark at the top and light at the bottom is read by where the text is: white up top, dark text below,
// both as they were written. This is what needs the slide's height to be right.
func TestAVerticalPageGradientIsReadWhereTheTextIs(t *testing.T) {
	body := `<text x="80" y="120" font-size="40" font-weight="bold" fill="#FFFFFF">顶部深色处的白字</text>` +
		`<text x="80" y="660" font-size="32" fill="#101820">底部浅色处的深字</text>`
	data, out, colours := svgPage(t, gradPage("url(#v)", body))
	if colours["顶部深色处的白字"] != "#FFFFFF" || colours["底部浅色处的深字"] != "#101820" || len(out.Adjusted) != 0 || len(out.Warnings) != 0 {
		t.Errorf("both texts read where they are: %v %q %q", colours, out.Adjusted, out.Warnings)
	}
	if found, unmeasured := measuredFindings(t, data); len(found) != 0 || unmeasured != 0 {
		t.Errorf("the checker agrees: %q (unmeasured %d)", found, unmeasured)
	}
	if found, _ := measuredFindings(t, withWhiteTextTurnedDark(t, data)); len(found) != 1 {
		t.Errorf("dark text at the dark top is flagged, the one at the light bottom is not: %q", found)
	}
}

// A page nobody could read is not a picture: its text is left unmeasured without telling the author about a picture.
func TestTextOnAnUnreadablePageIsUnmeasuredAndNotBlamedOnAPicture(t *testing.T) {
	text := qShape{pptxShapeStyle: pptxShapeStyle{Paras: []pptxParaStyle{{Runs: []pptxRunStyle{{Text: "字", Color: "#FFFFFF", SizePt: 20}}}}}, box: qBox{10, 10, 200, 40}, hasBox: true}
	d := &qDeck{slides: []qSlide{{n: 1, shapes: []qShape{text}, page: qBox{0, 0, 1280, 720}}}}
	if found := colorProblems(d); len(found) != 0 || d.unmeasured != 1 || len(d.notMeasured) != 0 {
		t.Errorf("findings %v, unmeasured %d, notMeasured %v", found, d.unmeasured, d.notMeasured)
	}
}
