package officedoc

import (
	"encoding/json"
	"strings"
	"testing"
)

var clampBlock = textBlock{widthIn: 4, heightIn: 1.2, insetX: 0.1, insetY: 0.05}

func plainParas(texts ...string) []para {
	var ps []para
	for _, s := range texts {
		ps = append(ps, para{text: s, size: 16})
	}
	return ps
}

func TestClampParasLeavesWhatFitsAlone(t *testing.T) {
	ps := plainParas("短")
	got, cut := clampParas(clampBlock, ps)
	if cut != "" || got[0].text != "短" {
		t.Errorf("got %q cut %q", got[0].text, cut)
	}
}

func TestClampParasCutsToTheLargestPrefixThatFitsAndKeepsTheRest(t *testing.T) {
	orig := strings.Repeat("缓存命中率只有六成，", 30)
	got, cut := clampParas(clampBlock, plainParas(orig))
	if len(got) != 1 || !strings.HasSuffix(got[0].text, ellipsis) {
		t.Fatalf("the kept text must end with an ellipsis: %+v", got)
	}
	if !clampBlock.fits(got) {
		t.Errorf("the cut text still does not fit: %v needs %.2f of %.2f", got[0].text, clampBlock.need(got), clampBlock.heightIn)
	}
	head := strings.TrimSuffix(got[0].text, ellipsis)
	if !strings.HasPrefix(orig, head) || !strings.HasSuffix(orig, cut) || len([]rune(head))+len([]rune(cut)) < len([]rune(orig))-8 {
		t.Errorf("kept %q + cut %q do not make up the original", head, cut)
	}
	// The cut is as late as it can be: the longest prefix that fits, found the slow way.
	best := 0
	for k := 0; k <= len([]rune(orig)); k++ {
		if kept, _ := keepRunes(plainParas(orig), k); clampBlock.fits(kept) {
			best = k
		}
	}
	if want, _ := keepRunes(plainParas(orig), best); want[0].text != got[0].text {
		t.Errorf("cut at %q, the longest that fits is %q", got[0].text, want[0].text)
	}
}

func TestClampParasDropsWholeParagraphsAndKeepsTheirLevels(t *testing.T) {
	ps := []para{
		{text: "第一点", size: 16, bullet: true},
		{text: "第一点的子点", size: 14, bullet: true, level: 1},
		{text: strings.Repeat("第二点很长很长，", 20), size: 16, bullet: true},
		{text: "第三点", size: 16, bullet: true},
	}
	tb := textBlock{widthIn: 5, heightIn: 0.9, insetX: 0.1, insetY: 0.05}
	got, cut := clampParas(tb, ps)
	if !tb.fits(got) || len(got) < 2 || got[0].text != "第一点" || got[1].level != 1 {
		t.Fatalf("kept %+v", got)
	}
	if !strings.HasSuffix(got[len(got)-1].text, ellipsis) {
		t.Errorf("the last kept paragraph closes with an ellipsis: %q", got[len(got)-1].text)
	}
	if !strings.HasSuffix(cut, "\n第三点") {
		t.Errorf("a dropped paragraph comes back on its own line: %q", cut)
	}
}

func TestClampParasDoesNotSplitAWordAndFixesBold(t *testing.T) {
	orig := strings.Repeat("the cache hit ratio stays far below target ", 12)
	got, cut := clampParas(clampBlock, plainParas(orig))
	rs := []rune(orig)
	at := len(rs) - len([]rune(cut)) // where the cut text starts in the original
	if isWord(rs[at-1]) && isWord(rs[at]) {
		t.Errorf("a word was split: %q | %q", string(rs[:at]), cut)
	}
	bold := "**" + strings.Repeat("加粗的很长的一段文字", 30) + "**"
	got, _ = clampParas(clampBlock, plainParas(bold))
	if strings.Count(got[0].text, "**")%2 != 0 {
		t.Errorf("an unbalanced bold marker would show up as text: %q", got[0].text)
	}
}

func TestClampParasNeverLeavesTheBoxEmpty(t *testing.T) {
	tiny := textBlock{widthIn: 1, heightIn: 0.1, insetX: 0.05, insetY: 0.05}
	got, cut := clampParas(tiny, plainParas(strings.Repeat("很长", 50)))
	if len(got) != 1 || got[0].text != ellipsis || cut != strings.Repeat("很长", 50) {
		t.Errorf("got %+v cut %q", got, cut)
	}
}

// createOne builds a one-slide deck and returns the create output and what inspect reads back from slide 2.
func createOne(t *testing.T, deck map[string]any) (createPptxOutput, pptxSlideInfo, []pptxIssue) {
	t.Helper()
	_, ts := newXlsxTools(t)
	deck["relative_path"] = "c.pptx"
	raw, err := run(t, ToolCreatePptx, ts, deck)
	if err != nil {
		t.Fatal(err)
	}
	var out createPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	insp, err := inspect(t, ts, map[string]any{"relative_path": "c.pptx"})
	if err != nil {
		t.Fatal(err)
	}
	return out, insp.Items[1], insp.Issues
}

func overflowIssues(issues []pptxIssue) []string {
	var out []string
	for _, is := range issues {
		if strings.Contains(is.Message, "may overflow") || strings.Contains(is.Message, "extends past") {
			out = append(out, is.Message)
		}
	}
	return out
}

// The three extremes of the probe: a point over 200 characters, a card over 80, a title over 40. The first two still
// fit by shrinking, so nothing is cut; the title shrinks to two lines.
func TestLongTextThatFitsAtASmallerSizeIsNotCut(t *testing.T) {
	long := strings.Repeat("缓存命中率只有六成首屏时间居高不下其余请求全部回源，", 10)
	card := strings.Repeat("区域共享缓存预算已批准", 8)
	title := strings.Repeat("三季度全省网络覆盖率升至百分之九十八", 3)
	for name, slide := range map[string]map[string]any{
		"point over 200":     {"layout": "bullets", "title": "单要点", "bullets": []string{long}},
		"card over 80":       {"layout": "bullets", "title": "卡片", "bullets": []string{card, "短要点"}},
		"title over 40":      {"layout": "bullets", "title": title, "bullets": []string{"甲", "乙"}},
		"stats label of 90":  {"layout": "stats", "title": "数字", "stats": []map[string]any{{"value": "98.6%", "label": card}, {"value": "1", "label": "甲"}}},
		"two column of 250 ": {"layout": "two_column", "title": "两栏", "left": map[string]any{"bullets": []string{long}}, "right": map[string]any{"bullets": []string{"短"}}},
	} {
		out, info, issues := createOne(t, map[string]any{"title": "边界", "slides": []map[string]any{slide}})
		if len(out.Warnings) != 0 {
			t.Errorf("%s: warnings %q", name, out.Warnings)
		}
		if got := overflowIssues(issues); len(got) != 0 {
			t.Errorf("%s: %q", name, got)
		}
		if strings.Contains(strings.Join(info.Text, ""), ellipsis) || strings.Contains(info.Notes, "被截掉") {
			t.Errorf("%s: text that fits was cut: %q / %q", name, info.Text, info.Notes)
		}
	}
}

func TestTextThatCannotFitIsCutWithAnEllipsisAndKeptInTheNotes(t *testing.T) {
	huge := strings.Repeat("缓存命中率只有六成首屏时间居高不下其余请求全部回源，", 120) + "末尾"
	for name, c := range map[string]struct {
		slide map[string]any
		what  string
		note  string // the slide's own notes, which must survive
	}{
		"points":    {map[string]any{"layout": "bullets", "title": "要点", "bullets": []string{huge}, "notes": "讲稿原有备注"}, "要点", "讲稿原有备注"},
		"title":     {map[string]any{"layout": "bullets", "title": strings.Repeat("三季度全省网络覆盖率升至百分之九十八", 9) + "末尾", "bullets": []string{"甲", "乙"}}, "标题", ""},
		"column":    {map[string]any{"layout": "two_column", "title": "两栏", "left": map[string]any{"bullets": []string{huge}}, "right": map[string]any{"bullets": []string{"短"}}}, "左栏", ""},
		"stat":      {map[string]any{"layout": "stats", "title": "数字", "stats": []map[string]any{{"value": "98.6%", "label": huge}, {"value": "1", "label": "甲"}}}, "第 1 个数字", ""},
		"step":      {map[string]any{"layout": "timeline", "title": "时间线", "steps": []map[string]any{{"title": "一", "detail": huge}, {"title": "二", "detail": "短"}}}, "第 1 步的说明", ""},
		"step name": {map[string]any{"layout": "timeline", "title": "时间线", "steps": []map[string]any{{"title": huge, "detail": "短"}, {"title": "二", "detail": "短"}}}, "第 1 步的标题", ""},
		"section":   {map[string]any{"layout": "section", "title": "章节", "body": huge}, "副标题", ""},
	} {
		out, info, issues := createOne(t, map[string]any{"title": "边界", "slides": []map[string]any{c.slide}})
		if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], c.what) || !strings.Contains(out.Warnings[0], "ellipsis") {
			t.Errorf("%s: want one warning naming %q, got %q", name, c.what, out.Warnings)
		}
		if got := overflowIssues(issues); len(got) != 0 {
			t.Errorf("%s: the cut text still overflows: %q", name, got)
		}
		if !strings.Contains(info.Notes, "【"+c.what+"放不下") || !strings.Contains(info.Notes, "末尾") {
			t.Errorf("%s: the notes must keep the cut text: %q", name, info.Notes)
		}
		if c.note != "" && !strings.Contains(info.Notes, c.note) {
			t.Errorf("%s: the slide's own notes were lost: %q", name, info.Notes)
		}
		if !strings.Contains(strings.Join(info.Text, "")+info.Title, ellipsis) && name != "step name" && name != "title" {
			t.Errorf("%s: no ellipsis on the slide: %q", name, info.Text)
		}
	}
}

func TestAFooterThatIsTooLongIsCutToOneLine(t *testing.T) {
	long := strings.Repeat("超长的稿子标题", 12)
	out, _, issues := createOne(t, map[string]any{"title": long, "slides": []map[string]any{{"layout": "bullets", "title": "页", "bullets": []string{"甲"}}}})
	if len(out.Warnings) != 0 {
		t.Errorf("a footer taken from the title is cut without a warning: %q", out.Warnings)
	}
	if got := overflowIssues(issues); len(got) != 0 {
		t.Errorf("%q", got)
	}
	out, _, _ = createOne(t, map[string]any{"title": "短", "footer": long, "slides": []map[string]any{{"layout": "bullets", "title": "页", "bullets": []string{"甲"}}}})
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "footer") {
		t.Errorf("a footer the user wrote is cut with a warning: %q", out.Warnings)
	}
}

func TestACoverLineOfAuthorAndDateIsCutToItsBox(t *testing.T) {
	out, _, issues := createOne(t, map[string]any{"title": "边界", "author": strings.Repeat("作者", 60), "date": "2026-12-17",
		"slides": []map[string]any{{"layout": "bullets", "title": "页", "bullets": []string{"甲"}}}})
	if len(out.Warnings) == 0 || !strings.Contains(strings.Join(out.Warnings, " "), "作者与日期") {
		t.Errorf("warnings: %q", out.Warnings)
	}
	if got := overflowIssues(issues); len(got) != 0 {
		t.Errorf("%q", got)
	}
}

// A card page is sparse by construction, so a card seldom overflows; the guard is there for when the thresholds move.
func TestACardTooFullForItsBoxIsCutLikeAnyOtherText(t *testing.T) {
	d := &deck{font: defaultFont, pal: palettes["blue"], fr: defaultFrame, numbers: true, cur: 2}
	huge := strings.Repeat("缓存命中率只有六成首屏时间居高不下，", 60) + "末尾"
	s := d.cardBulletsSlide(pptxSlideIn{Title: "卡片", Bullets: []string{huge, "短要点", "另一条"}})
	if len(d.warnings) != 1 || !strings.Contains(d.warnings[0], "第 1 点") {
		t.Fatalf("warnings %q", d.warnings)
	}
	if !strings.Contains(s.notes, "【第 1 点放不下") || !strings.Contains(s.notes, "末尾") || !strings.Contains(s.xml, ellipsis) {
		t.Errorf("the cut text goes to the notes and the card ends with an ellipsis: %q", s.notes)
	}
}
