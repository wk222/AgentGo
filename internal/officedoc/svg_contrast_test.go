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
	root, ts := newXlsxTools(t)
	raw, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "s.pptx", "title": "对比度", "theme": "mobile",
		"slides": []map[string]any{{"layout": "svg", "title": "对比度", "svg": contrastHead + body + `</svg>`}}})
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

func TestSvgContrastGuardLeavesWhatItCannotJudge(t *testing.T) {
	grad := `<defs><linearGradient id="g"><stop offset="0" stop-color="#FF8F1F"/><stop offset="1" stop-color="#00A3A1"/></linearGradient></defs>`
	body := grad + card(64, "url(#g)", "渐变底", "#FFFFFF", true) +
		`<rect x="384" y="240" width="256" height="180" fill="accent"/><text x="512" y="330" font-size="28" font-weight="bold" fill="#FFFFFF" fill-opacity="0.6" text-anchor="middle">半透明字</text>`
	_, out, colours := svgDeck(t, body)
	if colours["渐变底"] != "#FFFFFF" || len(out.Adjusted) != 0 {
		t.Errorf("text on a gradient is not judged: %v %q", colours, out.Adjusted)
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
	} {
		got := readableOn(c.orig, c.backing, c.need, pal)
		if got == "" || contrastRatio(got, c.backing) < c.need {
			t.Errorf("%s: %q gives %.2f", c.name, got, contrastRatio(got, c.backing))
			continue
		}
		if light := luminance(got) > luminance(c.backing); light != c.wantLight {
			t.Errorf("%s: %s is on the wrong side", c.name, got)
		}
	}
	if got := readableOn("FFFFFF", "777777", 21, pal); got != "" {
		t.Errorf("no colour reaches 21:1 on grey, got %s", got)
	}
}
