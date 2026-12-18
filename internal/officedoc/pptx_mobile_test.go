package officedoc

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const sldHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree>` +
	`<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`

const sldTail = `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sld>`

// A cover as company decks draw it: the title is a text box on the slide, the line under it an orphan subtitle
// placeholder with a place of its own; the layout has no placeholder for either.
const orphanCoverSlide = sldHead +
	`<p:sp><p:nvSpPr><p:cNvPr id="5" name="sub"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="subTitle" idx="1"/></p:nvPr></p:nvSpPr>` +
	`<p:spPr><a:xfrm><a:off x="938530" y="3490595"/><a:ext cx="10314305" cy="1168400"/></a:xfrm></p:spPr>` +
	`<p:txBody><a:bodyPr lIns="0" tIns="0" rIns="0" bIns="0" anchor="b"><a:noAutofit/></a:bodyPr><a:lstStyle/><a:p><a:pPr algn="ctr"/>` +
	`<a:r><a:rPr lang="zh-CN" sz="2000" b="1"><a:solidFill><a:srgbClr val="0070C0"/></a:solidFill><a:latin typeface="微软雅黑"/></a:rPr><a:t>样例部门 汇报人</a:t></a:r></a:p></p:txBody></p:sp>` +
	`<p:sp><p:nvSpPr><p:cNvPr id="2" name="标题 1"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr>` +
	`<p:spPr><a:xfrm><a:off x="2009680" y="1917999"/><a:ext cx="8172003" cy="1014730"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
	`<p:txBody><a:bodyPr wrap="square"><a:spAutoFit/></a:bodyPr><a:lstStyle><a:lvl1pPr algn="l"><a:defRPr sz="2600" b="1"/></a:lvl1pPr></a:lstStyle><a:p><a:pPr algn="ctr"/>` +
	`<a:r><a:rPr lang="zh-CN" sz="4000" b="1"><a:solidFill><a:srgbClr val="0070C0"/></a:solidFill></a:rPr><a:t>样例标题</a:t></a:r></a:p></p:txBody></p:sp>` + sldTail

// orphanCoverTemplate writes tpl/company.pptx with the cover of orphanCoverSlide (or the given first slide).
func orphanCoverTemplate(t *testing.T, root string, env Env, firstSlide string) {
	t.Helper()
	buildCompanyTemplate(t, root, env, "logo.png")
	path := filepath.Join(root, "tpl", "company.pptx")
	phs := placeholderSP(2, "Title 1", `type="ctrTitle"`, 0.9, 2.75, 11.0, 1.7, "单击此处编辑标题") +
		placeholderSP(3, "Subtitle 2", `type="subTitle" idx="1"`, 0.9, 4.6, 11.0, 0.9, "单击此处编辑副标题")
	data := rewriteZip(t, mustRead(t, path), func(name string, b []byte) []byte {
		switch name {
		case "ppt/slideLayouts/slideLayout1.xml":
			if !strings.Contains(string(b), phs) {
				t.Fatal("the cover layout no longer has the placeholders the test removes")
			}
			return []byte(strings.Replace(string(b), phs, "", 1))
		case "ppt/slides/slide1.xml":
			return []byte(firstSlide)
		}
		return b
	})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCoverWithoutPlaceholdersTakesItsFramesFromTheSampleSlide(t *testing.T) {
	root, env := tplEnv(t)
	orphanCoverTemplate(t, root, env, orphanCoverSlide)

	info, err := inspectPptx(env, inspectPptxInput{RelativePath: "tpl/company.pptx", Layouts: true})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, l := range info.Template.Layout {
		if l.ID == "1" {
			seen = l.Placeholders
		}
	}
	if !strings.Contains(strings.Join(seen, ";"), "ctrTitle x=") || !strings.Contains(strings.Join(seen, ";"), "subTitle#1 x=") {
		t.Errorf("inspect should show the cover's title and subtitle frames, got %v", seen)
	}

	out, parts := buildOnTemplate(t, env, createPptxInput{Title: "季度汇报", Subtitle: "某分公司", Author: "汇报人：某某", Date: "2026年12月",
		Closing: "谢谢", Slides: []pptxSlideIn{{Layout: "bullets", Title: "要点", Bullets: []string{"一", "二"}}}})
	for _, w := range out.Warnings {
		if strings.Contains(w, "no title placeholder") || strings.Contains(w, "no subtitle placeholder") {
			t.Errorf("the cover should have its placeholders: %s", w)
		}
	}
	layout := parts["ppt/slideLayouts/slideLayout1.xml"]
	for _, want := range []string{
		`<p:ph type="ctrTitle"/>`, `<p:ph type="subTitle" idx="1"/>`,
		`<a:off x="2009680" y="1917999"/><a:ext cx="8172003" cy="1014730"/>`, // the title frame of the sample slide
		`<a:off x="938530" y="3490595"/><a:ext cx="10314305" cy="1168400"/>`, // the subtitle frame
		`algn="ctr"`, `sz="4000"`, `sz="2000"`, `anchor="b"`, `<a:srgbClr val="0070C0"/>`, `typeface="微软雅黑"`,
	} {
		if !strings.Contains(layout, want) {
			t.Errorf("the promoted layout lacks %s", want)
		}
	}
	if strings.Contains(layout, "样例标题") || strings.Contains(layout, "样例部门") {
		t.Error("the sample slide's words must not reach the layout")
	}
	for _, n := range []string{"ppt/slides/slide1.xml", "ppt/slides/slide3.xml"} { // cover and closing sit on the cover layout
		s := parts[n]
		if !strings.Contains(s, `<p:ph type="ctrTitle"/>`) || strings.Contains(s, "样例") {
			t.Errorf("%s should fill the title placeholder:\n%s", n, s)
		}
	}
	cover := parts["ppt/slides/slide1.xml"]
	for _, want := range []string{"季度汇报", `<p:ph type="subTitle" idx="1"/>`, "某分公司", "汇报人：某某", "2026年12月"} {
		if !strings.Contains(cover, want) {
			t.Errorf("cover lacks %q", want)
		}
	}
	if strings.Index(cover, "季度汇报") > strings.Index(cover, "某分公司") {
		t.Error("the title comes before the lines under it")
	}
}

func TestCoverFramesAreOnlyTakenFromRealTextFrames(t *testing.T) {
	root, env := tplEnv(t)
	orphanCoverTemplate(t, root, env, sldHead+sldTail) // a first slide without any text
	out, parts := buildOnTemplate(t, env, createPptxInput{Title: "季度汇报", Slides: []pptxSlideIn{{Layout: "bullets", Title: "要点", Bullets: []string{"一", "二"}}}})
	if !strings.Contains(strings.Join(out.Warnings, "\n"), "no title placeholder") {
		t.Errorf("without frames to learn from the old fallback and its warning stay: %v", out.Warnings)
	}
	if strings.Contains(parts["ppt/slideLayouts/slideLayout1.xml"], `type="ctrTitle"`) {
		t.Error("nothing to promote: the layout must stay as it was")
	}
}

func TestCoverFramePicksTheBiggestTextWhenNoPlaceholderIsThere(t *testing.T) {
	frame := func(id int, y float64, size int, body string) string {
		return fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="f%d"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr>`+
			`<p:spPr>%s</p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="zh-CN" sz="%d"/><a:t>%s</a:t></a:r></a:p></p:txBody></p:sp>`,
			id, id, xfrmXML(1, y, 10, 1), size, body)
	}
	var doc struct {
		Shapes []cvShape `xml:"cSld>spTree>sp"`
	}
	slide := sldHead + frame(2, 1, 2000, "小") + frame(3, 2, 4000, "大") + frame(4, 4, 2000, "尾") + sldTail
	if err := xml.Unmarshal([]byte(slide), &doc); err != nil {
		t.Fatal(err)
	}
	title, sub := coverFrames(doc.Shapes)
	if title == nil || title.text() != "大" {
		t.Fatalf("the title is the frame with the biggest text, got %v", title)
	}
	if sub == nil || sub.text() != "尾" {
		t.Errorf("the line under the title is the next frame below it, got %v", sub)
	}
}

// --- the default template ---

// mobileLookalike makes builtin:mobile out of the test company template.
func mobileLookalike(t *testing.T) {
	t.Helper()
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	saved, savedDefault := builtinTemplates, defaultTemplate
	builtinTemplates = fstest.MapFS{"mobile.pptx": {Data: mustRead(t, filepath.Join(root, "tpl", "company.pptx"))}}
	defaultTemplate = "builtin:mobile"
	t.Cleanup(func() { builtinTemplates, defaultTemplate = saved, savedDefault })
}

func TestCreatePptxBuildsOnTheDefaultTemplateUnlessToldOtherwise(t *testing.T) {
	mobileLookalike(t)
	slides := []pptxSlideIn{{Layout: "bullets", Title: "要点", Bullets: []string{"一", "二"}}}
	for _, tc := range []struct {
		name, template, theme string
		want                  string // the template reported as the default one in use
		templateMode          bool   // the deck sits on the template (its logo is in the package)
	}{
		{"nothing named", "", "", "builtin:mobile", true},
		{"theme asks for plain", "", "blue", "", false},
		{"none asks for plain", "none", "", "", false},
		{"named template wins", "builtin:mobile", "blue", "", true},
	} {
		_, env := tplEnv(t)
		out, err := createPptx(env, createPptxInput{RelativePath: "o.pptx", Title: "汇报", Template: tc.template, Theme: tc.theme, Slides: slides})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		abs, _ := env.Resolve("o.pptx")
		parts := checkPackage(t, mustRead(t, abs))
		_, onTemplate := parts["ppt/media/logo.png"]
		if out.Template != tc.want {
			t.Errorf("%s: template = %q, want %q", tc.name, out.Template, tc.want)
		}
		if onTemplate != tc.templateMode {
			t.Errorf("%s: built on the template = %v, want %v", tc.name, onTemplate, tc.templateMode)
		}
	}
}

func TestDefaultTemplateMissingFromTheBuildFallsBackToPlainSlides(t *testing.T) {
	saved, savedDefault := builtinTemplates, defaultTemplate
	builtinTemplates, defaultTemplate = fstest.MapFS{}, "builtin:mobile"
	t.Cleanup(func() { builtinTemplates, defaultTemplate = saved, savedDefault })
	_, env := tplEnv(t)
	out, err := createPptx(env, createPptxInput{RelativePath: "o.pptx", Title: "汇报", Slides: []pptxSlideIn{{Layout: "bullets", Title: "要点", Bullets: []string{"一", "二"}}}})
	if err != nil {
		t.Fatalf("a build without the default template builds plain slides: %v", err)
	}
	if out.Template != "" {
		t.Errorf("template = %q", out.Template)
	}
}

// The real builtin:mobile, when this build carries it: it is a template (no words, no people) that builds decks.
func TestBuiltinMobileTemplateIsCleanAndBuildsDecks(t *testing.T) {
	if _, _, err := readBuiltin("builtin:mobile"); err != nil {
		t.Skip("this build has no builtin:mobile")
	}
	data, _, _ := readBuiltin("builtin:mobile")
	parts, order := readZipParts(t, data)
	for _, name := range order {
		for _, p := range personalParts {
			if strings.HasPrefix(name, p) {
				t.Errorf("personal part %s in the template", name)
			}
		}
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.Contains(string(parts[name]), "<a:t>") {
			t.Errorf("%s carries words", name)
		}
		if strings.HasPrefix(name, "ppt/notesSlides/") || strings.HasPrefix(name, "ppt/charts/") {
			t.Errorf("%s should not be in a template", name)
		}
	}
	if len(data) > 3<<20 {
		t.Errorf("builtin:mobile is %d bytes: layouts the cover and content slides do not use should have been left out", len(data))
	}

	tpl, err := loadTemplate(Env{}, "builtin:mobile")
	if err != nil {
		t.Fatal(err)
	}
	if tpl.cover == nil || tpl.cover.titlePH() == nil || tpl.cover.subtitlePH() == nil || tpl.cover.subtitlePH().Type != "subTitle" {
		t.Errorf("the cover needs a title and a subtitle placeholder: %+v", tpl.cover)
	}
	if tpl.content == nil || tpl.content.titlePH() == nil || tpl.brand == "" {
		t.Errorf("content layout / brand colour: %+v %q", tpl.content, tpl.brand)
	}

	saved := defaultTemplate
	defaultTemplate = "builtin:mobile"
	t.Cleanup(func() { defaultTemplate = saved })
	_, env := tplEnv(t)
	out, err := createPptx(env, createPptxInput{RelativePath: "o.pptx", Title: "季度汇报", Subtitle: "某分公司", Author: "汇报人", Date: "2026年12月", Closing: "谢谢",
		Slides: []pptxSlideIn{
			{Layout: "agenda", Title: "目录", Bullets: []string{"一、履职", "二、项目", "三、成长", "四、规划"}},
			{Layout: "bullets", Title: "要点", Bullets: []string{"甲", "乙", "丙"}},
			{Layout: "stats", Title: "数字", Stats: []pptxStatIn{{Value: "1", Label: "a"}, {Value: "2", Label: "b"}}},
			{Layout: "section", Title: "第二部分", Body: "说明"},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Template != "builtin:mobile" || len(out.Warnings) != 0 {
		t.Errorf("template %q, warnings %v", out.Template, out.Warnings)
	}
	abs, _ := env.Resolve("o.pptx")
	built := checkPackage(t, mustRead(t, abs))
	if !strings.Contains(built["ppt/slides/slide1.xml"], `<p:ph type="ctrTitle"/>`) || !strings.Contains(built["ppt/slides/slide1.xml"], "季度汇报") {
		t.Errorf("the cover should sit in the template's title placeholder:\n%s", built["ppt/slides/slide1.xml"])
	}
}
