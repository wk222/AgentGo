package officedoc

import (
	"strings"
	"testing"
)

func agendaDeck(t *testing.T, env Env, items ...[]string) (createPptxOutput, map[string]string) {
	t.Helper()
	var slides []pptxSlideIn
	for _, it := range items {
		slides = append(slides, pptxSlideIn{Layout: "agenda", Title: "目录", Bullets: it})
	}
	out, err := createPptx(env, createPptxInput{RelativePath: "a.pptx", Title: "汇报", Theme: "blue", Overwrite: true, Slides: slides})
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := env.Resolve("a.pptx")
	return out, checkPackage(t, mustRead(t, abs))
}

func TestAgendaSlideHasAHeadingAndANumberedPillPerEntry(t *testing.T) {
	_, env := tplEnv(t)
	for n := agendaMin; n <= agendaMax; n++ {
		var items []string
		for i := 0; i < n; i++ {
			items = append(items, "- 第"+string(rune('一'+i))+"部分·内容说明")
		}
		out, parts := agendaDeck(t, env, items)
		s := parts["ppt/slides/slide2.xml"] // the cover is slide 1
		if got := strings.Count(s, `name="Agenda pill `); got != n {
			t.Errorf("%d entries: %d pills", n, got)
		}
		for i := 1; i <= n; i++ {
			if !strings.Contains(s, "<a:t>"+twoDigits(i)+"</a:t>") {
				t.Errorf("%d entries: number %02d missing", n, i)
			}
		}
		if strings.Contains(s, "- 第") || !strings.Contains(s, "第一部分·内容说明") {
			t.Errorf("%d entries: the entries are written without their list marker", n)
		}
		if !strings.Contains(s, `<p:ph type="title"/>`) || !strings.Contains(s, "目录") {
			t.Errorf("%d entries: the heading is the slide's title", n)
		}
		if len(out.Review) != 0 || len(out.Warnings) != 0 {
			t.Errorf("%d entries: review %v warnings %v", n, out.Review, out.Warnings)
		}
		if !strings.Contains(s, "<a:outerShdw") || !strings.Contains(s, "<a:gradFill") {
			t.Errorf("%d entries: the pills carry a shadow and the numbers a gradient", n)
		}
	}
}

func twoDigits(i int) string { return string(rune('0'+i/10)) + string(rune('0'+i%10)) }

func TestAgendaRefusesTooFewTooManyOrNoEntries(t *testing.T) {
	_, env := tplEnv(t)
	for _, items := range [][]string{nil, {"一"}, {"一", " ", "-"}, {"一", "二", "三", "四", "五", "六", "七"}} {
		_, err := createPptx(env, createPptxInput{RelativePath: "a.pptx", Title: "汇报", Theme: "blue", Overwrite: true,
			Slides: []pptxSlideIn{{Layout: "agenda", Title: "目录", Bullets: items}}})
		if err == nil || !strings.Contains(err.Error(), "agenda needs 2 to 6 entries") {
			t.Errorf("%d entries: err = %v", len(items), err)
		}
	}
}

func TestAgendaCutsAnEntryThatCannotFitAndKeepsItInTheNotes(t *testing.T) {
	_, env := tplEnv(t)
	long := strings.Repeat("很长的目录条目", 30)
	out, parts := agendaDeck(t, env, []string{"短的", long})
	if !strings.Contains(strings.Join(out.Warnings, "\n"), "第 2 条") {
		t.Errorf("a cut entry is reported: %v", out.Warnings)
	}
	if !strings.Contains(parts["ppt/slides/slide2.xml"], "…") {
		t.Error("the cut entry ends with an ellipsis")
	}
	if !strings.Contains(parts["ppt/notesSlides/notesSlide2.xml"], "很长的目录条目") {
		t.Error("the cut text goes to the notes")
	}
}

func TestAgendaOnATemplateSitsOnTheContentLayoutAndKeepsItsOwnHeading(t *testing.T) {
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	out, parts := buildOnTemplate(t, env, createPptxInput{Slides: []pptxSlideIn{
		{Layout: "agenda", Title: "目录", Bullets: []string{"履职尽责", "阶段项目", "成长收获"}}}})
	if len(out.Warnings) != 0 {
		t.Errorf("warnings: %v", out.Warnings)
	}
	s := parts["ppt/slides/slide2.xml"]
	if !strings.Contains(s, "履职尽责") || strings.Count(s, `name="Agenda pill `) != 3 {
		t.Errorf("the entries are drawn as pills:\n%s", s)
	}
	if !strings.Contains(parts["ppt/slides/_rels/slide2.xml.rels"], "slideLayout2.xml") {
		t.Errorf("agenda should sit on the template's content layout: %s", parts["ppt/slides/_rels/slide2.xml.rels"])
	}
	// The layout's title placeholder is used with a place of its own: the heading stands at the left, not at the top.
	i := strings.Index(s, `<p:ph type="title"/>`)
	if i < 0 || !strings.Contains(s[i:i+400], "<a:off ") {
		t.Errorf("the heading placeholder has a frame of its own:\n%s", s)
	}
}
