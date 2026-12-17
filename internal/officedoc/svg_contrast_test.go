package officedoc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const contrastHead = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 720"><rect width="1280" height="720" fill="surface"/>`

// svgDeck creates a deck with one svg slide and returns the file, what create_pptx said and the text colours of the slide.
func svgDeck(t *testing.T, body string) ([]byte, createPptxOutput, map[string]string) {
	t.Helper()
	return svgPage(t, contrastHead+body+`</svg>`)
}

// svgPage is svgDeck for a whole svg, so that the first rectangle can be the page itself.
func svgPage(t *testing.T, svg string) ([]byte, createPptxOutput, map[string]string) {
	t.Helper()
	root, ts := newXlsxTools(t)
	raw, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "s.pptx", "title": "对比度", "theme": "mobile",
		"slides": []map[string]any{{"layout": "svg", "title": "对比度", "svg": svg}}})
	if err != nil {
		t.Fatal(err)
	}
	var out createPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	data := mustRead(t, root+"/s.pptx")
	d, err := analyzeDeck(data)
	if err != nil {
		t.Fatal(err)
	}
	colours := map[string]string{}
	for _, sh := range d.slides[len(d.slides)-1].shapes {
		for _, p := range sh.Paras {
			for _, r := range p.Runs {
				colours[strings.TrimSpace(r.Text)] = r.Color
			}
		}
	}
	return data, out, colours
}

func card(x int, fill, label, textFill string, big bool) string {
	attrs := `font-size="14"`
	if big {
		attrs = `font-size="28" font-weight="bold"`
	}
	return fmt.Sprintf(`<rect x="%d" y="240" width="256" height="180" fill="%s"/><text x="%d" y="330" %s fill="%s" text-anchor="middle">%s</text>`,
		x, fill, x+128, attrs, textFill, label)
}

// White on orange or teal and pale blue on mid blue are the mistakes a model makes with the theme colours; the writer
// turns them into readable ones, keeps the rest, and says what it did.
func TestSvgTextOnAColouredShapeIsMadeReadable(t *testing.T) {
	body := card(64, "accent", "橙底白字", "#FFFFFF", true) + card(384, "chart4", "青底白字", "#FFFFFF", false) +
		`<rect x="704" y="240" width="256" height="180" fill="secondary"/><text x="832" y="330" font-size="14" fill="soft" text-anchor="middle">蓝底浅字</text>` +
		card(1024, "primary", "深底白字", "#FFFFFF", false)
	data, out, colours := svgDeck(t, body)
	if got := findingsOf(t, data, colorProblems); len(got) > 0 {
		t.Errorf("the finished slide still has contrast findings: %q", got)
	}
	if colours["深底白字"] != "#FFFFFF" {
		t.Errorf("white on the dark primary is readable and must stay: %s", colours["深底白字"])
	}
	for _, label := range []string{"橙底白字", "青底白字", "蓝底浅字"} {
		if c := colours[label]; c == "#FFFFFF" || c == "#BFE0F5" || c == "" {
			t.Errorf("%s was not recoloured: %s", label, c)
		}
	}
	if len(out.Adjusted) != 3 || !strings.Contains(out.Adjusted[0], "slide 2") || !strings.Contains(strings.Join(out.Adjusted, "\n"), "橙底白字") {
		t.Errorf("adjusted = %q, want one line for each of the three texts, with the slide number", out.Adjusted)
	}
	if len(out.Warnings) != 0 {
		t.Errorf("a repair is not a warning: %q", out.Warnings)
	}
}

func TestSvgContrastGuardJudgesTranslucentPanelsAndLeavesTranslucentText(t *testing.T) {
	body := `<rect x="64" y="240" width="256" height="180" fill="#FF8F1F" fill-opacity="0.5"/><text x="192" y="330" font-size="28" font-weight="bold" fill="#FFFFFF" text-anchor="middle">半透明底</text>` +
		`<rect x="384" y="240" width="256" height="180" fill="accent"/><text x="512" y="330" font-size="28" font-weight="bold" fill="#FFFFFF" fill-opacity="0.6" text-anchor="middle">半透明字</text>`
	_, out, colours := svgDeck(t, body)
	// Half orange over the pale page is a pale orange: white on it is judged on that colour, and repaired.
	if colours["半透明底"] == "#FFFFFF" || len(out.Adjusted) != 1 || !strings.Contains(out.Adjusted[0], "半透明底") {
		t.Errorf("text on a translucent panel is judged on what shows through: %v %q", colours, out.Adjusted)
	}
	if colours["半透明字"] != "#FFFFFF" {
		t.Errorf("translucent text is left as the author wrote it: %s", colours["半透明字"])
	}
}

func TestReadableOnKeepsTheSideOfTheOriginal(t *testing.T) {
	pal := palettes["mobile"]
	for _, c := range []struct {
		name, orig, backing string
		need                float64
		wantLight           bool
	}{
		{"white on orange goes dark", "FFFFFF", "FF8F1F", 3.0, false},
		{"pale on mid blue goes dark when white is not enough", "BFE0F5", pal.Secondary, 4.5, false},
		{"dark on navy goes white", "1F2937", "14283C", 4.5, true},
		{"white on a lighter blue that white can serve", "BFE0F5", "0B4F8A", 4.5, true},
		{"white stays light on mid grey where both would do", "FFFFFF", "777777", 3.0, true},
		{"near black stays dark on mid grey where both would do", "111111", "777777", 3.0, false},
	} {
		got := readableOn(c.orig, []string{c.backing}, c.need, pal)
		if got == "" || contrastRatio(got, c.backing) < c.need {
			t.Errorf("%s: %q gives %.2f", c.name, got, contrastRatio(got, c.backing))
			continue
		}
		if light := luminance(got) > luminance(c.backing); light != c.wantLight {
			t.Errorf("%s: %s is on the wrong side", c.name, got)
		}
	}
	if got := readableOn("FFFFFF", []string{"777777"}, 21, pal); got != "" {
		t.Errorf("no colour reaches 21:1 on grey, got %s", got)
	}
	// The side is chosen against the average of the backings, not their sum.
	if got := readableOn("888888", []string{"6A6A6A", "6A6A6A"}, 3.0, pal); got != "FFFFFF" {
		t.Errorf("mid grey text on two dark greys goes white, got %q", got)
	}
	// A background that runs from dark to light: one colour must read on both ends or there is none.
	if got := readableOn("FFFFFF", []string{"101820", "F0F0F0"}, 3.0, pal); got != "" {
		t.Errorf("nothing reads on both a near-black and a near-white end, got %s", got)
	}
	if got := readableOn("333344", []string{"0A0A1A", "1A1A40"}, 4.5, pal); got != "FFFFFF" {
		t.Errorf("dark text on a dark gradient goes white, got %q", got)
	}
}

const darkGrad = `<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0A0A1A"/><stop offset="1" stop-color="#1A1A40"/></linearGradient>` +
	`<linearGradient id="m" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#101820"/><stop offset="1" stop-color="#F0F0F0"/></linearGradient></defs>`

func darkPage(fill, extra string) string {
	return `<rect width="1280" height="720" fill="` + fill + `"/>` + extra
}

// A dark page, solid or gradient, is judged like any other: pale text stays, dark text is turned light, and the
// finished slide has nothing left for the checker to flag.
func TestDarkPagesKeepPaleTextAndRepairDarkText(t *testing.T) {
	for _, c := range []struct{ name, page string }{
		{"black", `#000000`}, {"navy", `#0B1F3A`}, {"gradient", `url(#g)`},
	} {
		body := darkGrad + darkPage(c.page, `<text x="80" y="200" font-size="48" font-weight="bold" fill="#FFFFFF">白标题</text>`+
			`<text x="80" y="300" font-size="24" fill="#AAB4C8">浅灰蓝字</text><text x="80" y="380" font-size="24" fill="#222233">暗字</text>`)
		data, out, colours := svgDeck(t, body)
		if colours["白标题"] != "#FFFFFF" || colours["浅灰蓝字"] != "#AAB4C8" {
			t.Errorf("%s: readable pale text must stay: %v", c.name, colours)
		}
		if colours["暗字"] != "#FFFFFF" || len(out.Adjusted) != 1 || !strings.Contains(out.Adjusted[0], "暗字") {
			t.Errorf("%s: dark text on a dark page is repaired and reported once: %v %q", c.name, colours, out.Adjusted)
		}
		if got := findingsOf(t, data, colorProblems); len(got) > 0 {
			t.Errorf("%s: the finished slide still has contrast findings: %q", c.name, got)
		}
	}
}

// A page that runs from dark to light has no text colour that reads along its whole width: text across it is reported
// (the writer cannot fix it) and the checker agrees; text confined to one end is judged against that end only.
func TestTextAcrossADarkToLightGradientIsReported(t *testing.T) {
	body := darkGrad + darkPage(`url(#m)`, `<text x="640" y="200" font-size="48" font-weight="bold" fill="#FFFFFF" text-anchor="middle">横跨整个页面宽度的白字标题从最深一直到最浅</text>`+
		`<text x="960" y="400" font-size="32" fill="#101820">右端深字</text>`+`<text x="80" y="500" font-size="32" fill="#FFFFFF">左端白字</text>`)
	data, out, colours := svgDeck(t, body)
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "横跨整个页面宽度的白字") || !strings.Contains(out.Warnings[0], "solid panel") {
		t.Errorf("one warning for the text that crosses, got %q", out.Warnings)
	}
	if colours["右端深字"] != "#101820" || colours["左端白字"] != "#FFFFFF" || len(out.Adjusted) != 0 {
		t.Errorf("text confined to one end that reads there is left alone: %v %q", colours, out.Adjusted)
	}
	found := strings.Join(findingsOf(t, data, colorProblems), "\n")
	if !strings.Contains(found, "横跨整个页面宽度的白字") || strings.Contains(found, "右端深字") || strings.Contains(found, "左端白字") {
		t.Errorf("the checker flags the crossing text and nothing else: %q", found)
	}
}

// A translucent panel is not the colour of its own fill: white text on a 10% white panel over a dark page reads as
// white on dark. The checker used to measure it against the panel's white and flag it.
func TestWhiteTextOnAGlassPanelOverADarkPageIsFine(t *testing.T) {
	body := darkGrad + darkPage(`url(#g)`, `<rect x="80" y="120" width="1100" height="300" rx="20" fill="#FFFFFF" fill-opacity="0.1"/>`+
		`<text x="120" y="220" font-size="36" fill="#FFFFFF">玻璃卡片上的白字</text>`)
	data, out, colours := svgDeck(t, body)
	if colours["玻璃卡片上的白字"] != "#FFFFFF" || len(out.Adjusted) != 0 || len(out.Warnings) != 0 {
		t.Errorf("white on glass over dark is left alone: %v %q %q", colours, out.Adjusted, out.Warnings)
	}
	if got := findingsOf(t, data, colorProblems); len(got) > 0 {
		t.Errorf("checker false positive on a glass panel: %q", got)
	}
}
