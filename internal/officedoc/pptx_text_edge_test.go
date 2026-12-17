package officedoc

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Text that does not come from the built-in layouts: a template's placeholders and the text edit_pptx writes into
// an existing shape. Both take the same care as a new deck: language, direction and emoji font follow the text, and what
// does not fit is cut with an ellipsis, the rest kept in the notes.

func TestRunAndParagraphPropertyHelpers(t *testing.T) {
	selfClosing := `<a:rPr lang="zh-CN" altLang="en-US" dirty="0"/>`
	withKids := `<a:rPr lang="zh-CN" sz="2400"><a:solidFill><a:srgbClr val="112233"/></a:solidFill><a:latin typeface="Arial"/><a:ea typeface="Arial"/><a:hlinkClick r:id="rId2"/></a:rPr>`
	for _, c := range []struct{ name, in, want string }{
		{"self-closing", selfClosing, `<a:rPr lang="zh-CN" altLang="en-US" dirty="0"><a:latin typeface="Segoe UI Emoji"/><a:ea typeface="Segoe UI Emoji"/><a:cs typeface="Segoe UI Emoji"/><a:sym typeface="Segoe UI Emoji"/></a:rPr>`},
		{"fonts replaced, before the link", withKids, `<a:rPr lang="zh-CN" sz="2400"><a:solidFill><a:srgbClr val="112233"/></a:solidFill><a:latin typeface="Segoe UI Emoji"/><a:ea typeface="Segoe UI Emoji"/><a:cs typeface="Segoe UI Emoji"/><a:sym typeface="Segoe UI Emoji"/><a:hlinkClick r:id="rId2"/></a:rPr>`},
	} {
		if got := emojiRPr(c.in); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if got := strings.Count(emojiRPr(withKids), "<a:latin"); got != 1 {
		t.Errorf("the old latin font must go: %d", got)
	}

	if got := withLang(selfClosing, "ja-JP"); got != `<a:rPr lang="ja-JP" altLang="en-US" dirty="0"/>` {
		t.Errorf("the language is replaced, altLang is not: %s", got)
	}
	if got := withLang(`<a:rPr altLang="en-US"/>`, "ko-KR"); got != `<a:rPr lang="ko-KR" altLang="en-US"/>` {
		t.Errorf("a missing language is added: %s", got)
	}

	for _, c := range []struct {
		name, pPr string
		rtl       bool
		want      string
	}{
		{"nothing to say", "", false, ""},
		{"right to left from nothing", "", true, `<a:pPr rtl="1"/>`},
		{"added to existing properties", `<a:pPr marL="0" indent="0"><a:buNone/></a:pPr>`, true, `<a:pPr rtl="1" marL="0" indent="0"><a:buNone/></a:pPr>`},
		{"added to a self-closing one", `<a:pPr algn="l"/>`, true, `<a:pPr rtl="1" algn="l"/>`},
		{"not doubled", `<a:pPr rtl="1" algn="r"/>`, true, `<a:pPr rtl="1" algn="r"/>`},
		{"taken off for left to right text", `<a:pPr rtl="1" algn="r"/>`, false, `<a:pPr algn="r"/>`},
		{"left to right text keeps its properties", `<a:pPr marL="0"/>`, false, `<a:pPr marL="0"/>`},
	} {
		if got := withDirection(c.pPr, c.rtl); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
	if !shrinksItself([]byte(`<p:sp><p:txBody><a:bodyPr><a:normAutofit/></a:bodyPr></p:txBody></p:sp>`)) ||
		!shrinksItself([]byte(`<a:bodyPr><a:spAutoFit/></a:bodyPr>`)) || shrinksItself([]byte(`<a:bodyPr wrap="square"/>`)) {
		t.Error("a shape that resizes itself is told from one that does not")
	}
}

func TestInsetsOfReadsTheTextBodyOrUsesTheDefaults(t *testing.T) {
	x, y := insetsOf([]byte(`<p:sp><p:txBody><a:bodyPr wrap="square" lIns="182880" tIns="91440" rIns="182880" bIns="91440"><a:noAutofit/></a:bodyPr>`))
	if x != 0.2 || y != 0.1 {
		t.Errorf("explicit insets: %v %v", x, y)
	}
	if x, y := insetsOf([]byte(`<p:sp><p:txBody><a:bodyPr wrap="square"/>`)); x != 0.1 || y != 0.05 {
		t.Errorf("default insets: %v %v", x, y)
	}
	if x, y := insetsOf([]byte(`<p:sp></p:sp>`)); x != 0.1 || y != 0.05 {
		t.Errorf("no body properties: %v %v", x, y)
	}
}

func TestTextFrameCutsWhatDoesNotFit(t *testing.T) {
	f := textFrame{width: 6, height: 1.2, size: 24, insetX: 0.1, insetY: 0.05}
	if kept, cut := f.fitText("短文本"); kept != "短文本" || cut != "" {
		t.Errorf("text that fits is left alone: %q %q", kept, cut)
	}
	long := strings.Repeat("缓存命中率偏低需要排查。", 40) + "末尾"
	kept, cut := f.fitText(long)
	if !strings.HasSuffix(kept, "…") || !strings.HasSuffix(cut, "末尾") || strings.Contains(kept, "末尾") {
		t.Errorf("cut at the end with an ellipsis, the end kept apart: %q | %q", kept, cut)
	}
	if !(textBlock{widthIn: 6, heightIn: 1.2, insetX: 0.1, insetY: 0.05}).fits([]para{{text: kept, size: 24}}) {
		t.Errorf("what is kept must fit: %q", kept)
	}
	// Paragraphs stay paragraphs, and the cut falls in the last one kept.
	f.height = 2.0
	lines := []string{"第一段", "第二段", strings.Repeat("很长的第三段。", 50)}
	kept, cut = f.fitText(strings.Join(lines, "\n"))
	parts := strings.Split(kept, "\n")
	if len(parts) < 3 || parts[0] != "第一段" || parts[1] != "第二段" || !strings.HasSuffix(parts[len(parts)-1], "…") || cut == "" {
		t.Errorf("paragraphs: kept %q cut %q", kept, cut)
	}
}

func editedDeck(t *testing.T, notes string, ops ...map[string]any) (editPptxOutput, map[string]string) {
	t.Helper()
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "d.pptx", "title": "编辑", "slides": []map[string]any{
		{"layout": "bullets", "title": "要点页的标题写成一句结论", "bullets": []string{"第一条要点写得稍长一些", "第二条要点写得稍长一些", "第三条要点写得稍长一些", "第四条要点写得稍长一些", "第五条要点写得稍长一些", "第六条要点写得稍长一些"}, "notes": notes}}}); err != nil {
		t.Fatal(err)
	}
	raw, err := run(t, ToolEditPptx, ts, map[string]any{"relative_path": "d.pptx", "operations": ops})
	if err != nil {
		t.Fatal(err)
	}
	var out editPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	raw2, _ := readZipParts(t, mustRead(t, root+"/d.pptx"))
	parts := map[string]string{}
	for name, b := range raw2 {
		parts[name] = string(b)
	}
	return out, parts
}

func notesOf(parts map[string]string) string {
	var all []string
	for name, b := range parts {
		if strings.HasPrefix(name, "ppt/notesSlides/notesSlide") && strings.HasSuffix(name, ".xml") {
			all = append(all, b)
		}
	}
	return strings.Join(all, "\n")
}

// set_text on a shape that cannot grow: the text that fits stays, what does not is cut with an ellipsis, and the notes
// keep the old speaker notes and gain the cut text.
func TestSetTextCutsOverlongTextAndKeepsTheRestInTheNotes(t *testing.T) {
	long := strings.Repeat("缓存命中率偏低，需要逐项排查原因。", 60) + "末尾标记"
	out, parts := editedDeck(t, "原有的备注", map[string]any{"op": "set_text", "slide": 2, "shape": "body", "text": long})
	slide := parts["ppt/slides/slide2.xml"]
	if strings.Contains(slide, "末尾标记") || !strings.Contains(slide, "…</a:t>") {
		t.Errorf("the text must be cut with an ellipsis:\n%s", slide)
	}
	notes := notesOf(parts)
	if !strings.Contains(notes, "原有的备注") || !strings.Contains(notes, "末尾标记") || !strings.Contains(notes, "放不下") {
		t.Errorf("the notes keep what was there and what was cut: %s", notes)
	}
	if len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "cut with an ellipsis") || !strings.Contains(out.Notes[0], "speaker notes") {
		t.Errorf("the caller is told: %q", out.Notes)
	}
	// Text that fits is written as it always was, with nothing to report.
	out, parts = editedDeck(t, "原有的备注", map[string]any{"op": "set_text", "slide": 2, "shape": "body", "text": "新的第一条\n新的第二条"})
	if len(out.Notes) != 0 || strings.Contains(notesOf(parts), "放不下") || !strings.Contains(parts["ppt/slides/slide2.xml"], "新的第二条") {
		t.Errorf("fitting text: notes %q", out.Notes)
	}
}

// A deck that never had speaker notes has no notes master to build a notes page on: the cut text then goes into the
// message instead, so it is still not lost.
func TestSetTextOnADeckWithoutNotesReportsTheCutTextInTheMessage(t *testing.T) {
	long := strings.Repeat("缓存命中率偏低，需要逐项排查原因。", 60) + "末尾标记"
	out, parts := editedDeck(t, "", map[string]any{"op": "set_text", "slide": 2, "shape": "body", "text": long})
	if len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "could not be kept in the speaker notes") || !strings.HasSuffix(out.Notes[0], "末尾标记") {
		t.Errorf("the message carries the cut text: %q", out.Notes)
	}
	if !strings.Contains(parts["ppt/slides/slide2.xml"], "…</a:t>") {
		t.Error("the slide text is still cut")
	}
}

// A shape whose text box shrinks its text on its own is not cut: the viewer fits it.
func TestSetTextLeavesAShapeThatShrinksItselfAlone(t *testing.T) {
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "d.pptx", "title": "编辑", "slides": []map[string]any{
		{"layout": "bullets", "title": "要点页的标题写成一句结论", "bullets": []string{"第一条要点写得稍长一些", "第二条要点写得稍长一些", "第三条要点写得稍长一些", "第四条要点写得稍长一些", "第五条要点写得稍长一些", "第六条要点写得稍长一些"}}}}); err != nil {
		t.Fatal(err)
	}
	auto := mutate(t, mustRead(t, root+"/d.pptx"), func(name, body string) string {
		if name != "ppt/slides/slide2.xml" {
			return body
		}
		return strings.ReplaceAll(body, "<a:noAutofit/>", "<a:normAutofit/>")
	})
	if err := os.WriteFile(root+"/d.pptx", auto, 0o644); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("缓存命中率偏低，需要逐项排查原因。", 60) + "末尾标记"
	raw, err := run(t, ToolEditPptx, ts, map[string]any{"relative_path": "d.pptx", "operations": []map[string]any{
		{"op": "set_text", "slide": 2, "shape": "body", "text": long}}})
	if err != nil {
		t.Fatal(err)
	}
	parts, _ := readZipParts(t, mustRead(t, root+"/d.pptx"))
	if !strings.Contains(string(parts["ppt/slides/slide2.xml"]), "末尾标记") || strings.Contains(raw, "cut with an ellipsis") {
		t.Errorf("an auto-fitting shape keeps all of its text: %s", raw)
	}
}

// Language, direction and emoji font follow the new text; Chinese and Latin text keep the language the author set.
func TestSetTextTagsLanguageDirectionAndEmoji(t *testing.T) {
	_, parts := editedDeck(t, "备注", map[string]any{"op": "set_text", "slide": 2, "shape": "body",
		"text": "معدل إصابة ذاكرة التخزين المؤقت 62%\nキャッシュのヒット率が低い\n캐시 적중률이 낮습니다\n上线成功 🚀 增长 38%\nplain English line"})
	slide := parts["ppt/slides/slide2.xml"]
	paras := strings.Split(slide, "<a:p>")
	var body []string
	for _, p := range paras {
		for _, key := range []string{"معدل", "キャッシュ", "캐시", "上线成功", "plain English"} {
			if strings.Contains(p, key) {
				body = append(body, p)
			}
		}
	}
	if len(body) != 5 {
		t.Fatalf("want the five new paragraphs, found %d:\n%s", len(body), slide)
	}
	for i, want := range []string{`rtl="1"`, `lang="ja-JP"`, `lang="ko-KR"`, `Segoe UI Emoji`, `lang="zh-CN"`} {
		if !strings.Contains(body[i], want) {
			t.Errorf("paragraph %d lacks %s: %s", i+1, want, body[i])
		}
	}
	if !strings.Contains(body[0], `lang="ar-SA"`) {
		t.Errorf("the Arabic paragraph is tagged ar-SA: %s", body[0])
	}
	for i, p := range body {
		if i != 0 && strings.Contains(p, `rtl="1"`) {
			t.Errorf("only the Arabic paragraph runs right to left: %s", p)
		}
	}
	// The emoji is a run of its own: the text around it keeps the text font.
	runs := strings.Split(body[3], "<a:r>")
	var rocket, before string
	for k, r := range runs {
		if strings.Contains(r, "🚀") && k > 0 {
			rocket, before = r, runs[k-1]
		}
	}
	if !strings.Contains(rocket, "Segoe UI Emoji") || strings.Contains(before, "Segoe UI Emoji") || !strings.Contains(before, "上线成功 ") {
		t.Errorf("the emoji is a run of its own in the emoji font, its neighbour keeps the text font: %q | %q", rocket, before)
	}
}

// ---- template placeholders ----

func templateTitleXML(t *testing.T, slide string) string {
	t.Helper()
	for _, sp := range strings.Split(slide, "<p:sp>") {
		if strings.Contains(sp, `type="title"`) || strings.Contains(sp, `type="ctrTitle"`) {
			return sp[:strings.Index(sp, "</p:sp>")]
		}
	}
	t.Fatalf("no title shape in %s", slide)
	return ""
}

func TestTemplateTitlesAndCoverLinesAreCutWithAnEllipsis(t *testing.T) {
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	longTitle := strings.Repeat("三季度覆盖率持续提升，", 14) + "标题末尾"
	longLine := strings.Repeat("网络部与规划部联合编制，", 20) + "行末尾"
	out, parts := buildOnTemplate(t, env, createPptxInput{
		Title: strings.Repeat("封面标题写得很长很长，", 12) + "封面末尾", Subtitle: longLine, Author: "网络部",
		Slides: []pptxSlideIn{
			{Layout: "bullets", Title: longTitle, Bullets: []string{"要点一", "要点二"}, Notes: "原备注"},
			{Layout: "bullets", Title: "一句话就放得下的结论标题", Bullets: []string{"要点一"}},
		},
	})
	cover, content, short := parts["ppt/slides/slide1.xml"], parts["ppt/slides/slide2.xml"], parts["ppt/slides/slide3.xml"]
	if title := templateTitleXML(t, content); strings.Contains(title, "标题末尾") || !strings.Contains(title, "…</a:t>") {
		t.Errorf("the content title is cut with an ellipsis: %s", title)
	}
	if title := templateTitleXML(t, cover); strings.Contains(title, "封面末尾") || !strings.Contains(title, "…</a:t>") {
		t.Errorf("the cover title is cut with an ellipsis: %s", title)
	}
	if strings.Contains(cover, "行末尾") || !strings.Contains(cover, "…</a:t>") {
		t.Errorf("the subtitle line is cut with an ellipsis: %s", cover)
	}
	if !strings.Contains(templateTitleXML(t, short), "一句话就放得下的结论标题") || strings.Contains(templateTitleXML(t, short), "…") {
		t.Error("a title that fits is left whole")
	}
	notes := notesOf(parts)
	for _, want := range []string{"原备注", "标题末尾", "封面末尾", "行末尾", "放不下"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes should hold %q:\n%s", want, notes)
		}
	}
	joined := strings.Join(out.Warnings, "\n")
	if strings.Count(joined, "cut with an ellipsis") != 3 {
		t.Errorf("one warning for each cut text (content title, cover title, cover line): %q", out.Warnings)
	}
}

func TestTemplatePlaceholdersCarryLanguageDirectionAndEmoji(t *testing.T) {
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	_, parts := buildOnTemplate(t, env, createPptxInput{
		Title: "キャッシュの改善", Subtitle: "معدل إصابة ذاكرة التخزين",
		Slides: []pptxSlideIn{
			{Layout: "bullets", Title: "增长 38% 🚀 全部达标", Bullets: []string{"要点"}},
			{Layout: "bullets", Title: "שיעור פגיעות המטמון נמוך", Bullets: []string{"要点"}},
		},
	})
	cover := parts["ppt/slides/slide1.xml"]
	if title := templateTitleXML(t, cover); !strings.Contains(title, `lang="ja-JP"`) {
		t.Errorf("the Japanese cover title is tagged ja-JP: %s", title)
	}
	if !strings.Contains(cover, `rtl="1"`) || !strings.Contains(cover, `lang="ar-SA"`) {
		t.Errorf("the Arabic subtitle runs right to left: %s", cover)
	}
	if title := templateTitleXML(t, parts["ppt/slides/slide2.xml"]); !strings.Contains(title, "Segoe UI Emoji") || !strings.Contains(title, "增长 38% </a:t>") {
		t.Errorf("the emoji in a title is a run of its own in the emoji font: %s", title)
	}
	if title := templateTitleXML(t, parts["ppt/slides/slide3.xml"]); !strings.Contains(title, `rtl="1"`) || !strings.Contains(title, `lang="he-IL"`) {
		t.Errorf("the Hebrew title runs right to left: %s", title)
	}
}
