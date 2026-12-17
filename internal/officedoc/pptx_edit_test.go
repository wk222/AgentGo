package officedoc

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/xuri/excelize/v2"
)

type editFixture struct {
	root string
	ts   []tool.BaseTool
	rel  string
	out  createPptxOutput
}

func newEditFixture(t *testing.T) *editFixture {
	t.Helper()
	root, ts := newXlsxTools(t)
	writeTestPNG(t, root)
	raw, err := run(t, ToolCreatePptx, ts, sampleDeck())
	if err != nil {
		t.Fatal(err)
	}
	f := &editFixture{root: root, ts: ts, rel: "decks/review.pptx"}
	if err := json.Unmarshal([]byte(raw), &f.out); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *editFixture) data(t *testing.T, rel string) []byte {
	t.Helper()
	return mustRead(t, filepath.Join(f.root, filepath.FromSlash(rel)))
}

// edit runs edit_pptx into save_as, so the original stays comparable.
func (f *editFixture) edit(t *testing.T, ops ...map[string]any) (editPptxOutput, error) {
	t.Helper()
	raw, err := run(t, ToolEditPptx, f.ts, map[string]any{
		"relative_path": f.rel, "save_as": "decks/edited.pptx", "overwrite": true, "operations": ops,
	})
	var out editPptxOutput
	if err == nil {
		if jerr := json.Unmarshal([]byte(raw), &out); jerr != nil {
			t.Fatal(jerr)
		}
	}
	return out, err
}

func (f *editFixture) mustEdit(t *testing.T, ops ...map[string]any) []byte {
	t.Helper()
	if _, err := f.edit(t, ops...); err != nil {
		t.Fatal(err)
	}
	data := f.data(t, "decks/edited.pptx")
	checkPackage(t, data)
	return data
}

func (f *editFixture) inspect(t *testing.T, rel string) inspectPptxOutput {
	t.Helper()
	raw, err := run(t, ToolInspectPptx, f.ts, map[string]any{"relative_path": rel})
	if err != nil {
		t.Fatal(err)
	}
	var out inspectPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *editFixture) slideOf(t *testing.T, title string) int {
	t.Helper()
	for i, line := range f.out.Outline {
		if strings.Contains(line, title) {
			return i + 1
		}
	}
	t.Fatalf("no slide titled %q in %v", title, f.out.Outline)
	return 0
}

func rawParts(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, zf := range zr.File {
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[zf.Name] = b
	}
	return out
}

func TestEditPptxReplaceTextSpansRunsAndTouchesOnlyThatSlide(t *testing.T) {
	f := newEditFixture(t)
	before := rawParts(t, f.data(t, f.rel))
	// "98.6%" is bold in the source, so this phrase crosses three runs.
	data := f.mustEdit(t, map[string]any{"op": "replace_text", "slide": 2, "find": "覆盖率 98.6%，较二季度", "replace": "覆盖率 99.1%，较上季度"})
	after := rawParts(t, data)

	info := f.inspect(t, "decks/edited.pptx")
	if !strings.Contains(strings.Join(info.Items[1].Text, "\n"), "覆盖率 99.1%，较上季度提升 0.4 个百分点") {
		t.Fatalf("slide 2 text = %v", info.Items[1].Text)
	}
	changed := 0
	for name, b := range before {
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") && !bytes.Equal(b, after[name]) {
			changed++
		}
	}
	if changed != 1 {
		t.Errorf("%d slide parts changed, want exactly 1", changed)
	}
	for _, name := range []string{"ppt/theme/theme1.xml", "ppt/slideMasters/slideMaster1.xml", "ppt/slideLayouts/slideLayout1.xml"} {
		if !bytes.Equal(before[name], after[name]) {
			t.Errorf("%s was modified", name)
		}
	}
}

func TestEditPptxReplaceTextEverywhereAndMissing(t *testing.T) {
	f := newEditFixture(t)
	out, err := f.edit(t, map[string]any{"op": "replace_text", "find": "覆盖率", "replace": "覆盖水平"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Results[0], "slide(s)") {
		t.Errorf("result = %v", out.Results)
	}
	if _, err := f.edit(t, map[string]any{"op": "replace_text", "find": "不存在的短语", "replace": "x"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing text must fail, got %v", err)
	}
}

func TestEditPptxIsAllOrNothing(t *testing.T) {
	f := newEditFixture(t)
	before := f.data(t, f.rel)
	_, err := run(t, ToolEditPptx, f.ts, map[string]any{"relative_path": f.rel, "operations": []map[string]any{
		{"op": "set_text", "slide": 1, "shape": "title", "text": "新标题"},
		{"op": "delete_slide", "slide": 99},
	}})
	if err == nil || !strings.Contains(err.Error(), "operations[1]") {
		t.Fatalf("err = %v", err)
	}
	if !bytes.Equal(before, f.data(t, f.rel)) {
		t.Error("a failed batch changed the file")
	}
	entries, _ := os.ReadDir(filepath.Join(f.root, "decks"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak-") {
			t.Errorf("failed batch left a backup %s", e.Name())
		}
	}
}

func TestEditPptxSetTextKeepsFormattingAndExplainsAmbiguity(t *testing.T) {
	f := newEditFixture(t)
	data := f.mustEdit(t, map[string]any{"op": "set_text", "slide": 1, "shape": "title", "text": "全新的封面标题"})
	if info := f.inspect(t, "decks/edited.pptx"); !strings.Contains(info.Items[0].Title, "全新的封面标题") {
		t.Errorf("title = %q", info.Items[0].Title)
	}
	if !regexp.MustCompile(`<a:rPr[^>]*sz=`).Match(rawParts(t, data)["ppt/slides/slide1.xml"]) {
		t.Error("the new paragraph lost the run properties")
	}
	_, err := f.edit(t, map[string]any{"op": "set_text", "slide": 1, "shape": "不存在", "text": "x"})
	if err == nil || !strings.Contains(err.Error(), "shapes here:") {
		t.Errorf("a miss must list the shapes: %v", err)
	}
}

func TestEditPptxNotes(t *testing.T) {
	f := newEditFixture(t)
	f.mustEdit(t,
		map[string]any{"op": "set_notes", "slide": 2, "text": "改过的备注\n第二段"},
		map[string]any{"op": "set_notes", "slide": 3, "text": "给没有备注的页新建备注"})
	info := f.inspect(t, "decks/edited.pptx")
	if !strings.Contains(info.Items[1].Notes, "改过的备注") || !strings.Contains(info.Items[2].Notes, "新建备注") {
		t.Errorf("notes = %q / %q", info.Items[1].Notes, info.Items[2].Notes)
	}
}

func TestEditPptxDeleteSlideRemovesWhatOnlyItUsed(t *testing.T) {
	f := newEditFixture(t)
	n := f.slideOf(t, "覆盖率逐季提升")
	before := rawParts(t, f.data(t, f.rel))
	data := f.mustEdit(t, map[string]any{"op": "delete_slide", "slide": n})
	after := rawParts(t, data)

	if got := len(f.inspect(t, "decks/edited.pptx").Items); got != len(f.out.Outline)-1 {
		t.Errorf("slides = %d, want %d", got, len(f.out.Outline)-1)
	}
	count := func(parts map[string][]byte, prefix string) int {
		c := 0
		for name := range parts {
			if strings.HasPrefix(name, prefix) && !strings.Contains(name, "_rels") {
				c++
			}
		}
		return c
	}
	if count(after, "ppt/charts/chart") != count(before, "ppt/charts/chart")-1 || count(after, "ppt/embeddings/") != count(before, "ppt/embeddings/")-1 {
		t.Errorf("chart parts %d→%d, workbooks %d→%d", count(before, "ppt/charts/chart"), count(after, "ppt/charts/chart"),
			count(before, "ppt/embeddings/"), count(after, "ppt/embeddings/"))
	}
	if _, err := f.edit(t, map[string]any{"op": "delete_slide", "slide": 1}, map[string]any{"op": "delete_slide", "slide": 1}); err != nil {
		t.Fatal(err) // deleting down to few slides is fine…
	}
}

func TestEditPptxMoveAndDuplicate(t *testing.T) {
	f := newEditFixture(t)
	n := f.slideOf(t, "覆盖率逐季提升")
	titles := func(rel string) []string {
		var out []string
		for _, it := range f.inspect(t, rel).Items {
			out = append(out, it.Title)
		}
		return out
	}
	orig := titles(f.rel)

	f.mustEdit(t, map[string]any{"op": "move_slide", "slide": n, "to": 2})
	moved := titles("decks/edited.pptx")
	if moved[1] != orig[n-1] || len(moved) != len(orig) {
		t.Errorf("after move: %v", moved)
	}

	before := rawParts(t, f.data(t, f.rel))
	data := f.mustEdit(t, map[string]any{"op": "duplicate_slide", "slide": n}, map[string]any{"op": "duplicate_slide", "slide": 2, "to": 1})
	dup := titles("decks/edited.pptx")
	if len(dup) != len(orig)+2 || dup[n+1] != orig[n-1] || dup[0] != orig[1] {
		t.Errorf("after duplicate: %v", dup)
	}
	after := rawParts(t, data)
	charts := func(m map[string][]byte) int {
		c := 0
		for name := range m {
			if regexp.MustCompile(`^ppt/charts/chart\d+\.xml$`).MatchString(name) {
				c++
			}
		}
		return c
	}
	if charts(after) != charts(before)+1 {
		t.Errorf("charts %d→%d: the copy must own its chart", charts(before), charts(after))
	}
	// The slide that has notes keeps them on the copy.
	notesBefore := 0
	for name := range before {
		if regexp.MustCompile(`^ppt/notesSlides/notesSlide\d+\.xml$`).MatchString(name) {
			notesBefore++
		}
	}
	f.mustEdit(t, map[string]any{"op": "duplicate_slide", "slide": 2})
	notesAfter := 0
	for name := range rawParts(t, f.data(t, "decks/edited.pptx")) {
		if regexp.MustCompile(`^ppt/notesSlides/notesSlide\d+\.xml$`).MatchString(name) {
			notesAfter++
		}
	}
	if notesAfter != notesBefore+1 {
		t.Errorf("notes pages %d→%d", notesBefore, notesAfter)
	}
}

func TestEditPptxReplaceImageFitsTheFrame(t *testing.T) {
	f := newEditFixture(t)
	img := image.NewRGBA(image.Rect(0, 0, 200, 400)) // portrait: the old picture is landscape
	for y := 0; y < 400; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.RGBA{200, uint8(y / 2), 20, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "assets", "tall.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	n := f.slideOf(t, "站点分布示意")
	before := rawParts(t, f.data(t, f.rel))
	data := f.mustEdit(t, map[string]any{"op": "replace_image", "slide": n, "image": "assets/tall.png"})
	after := rawParts(t, data)

	media := 0
	for name := range after {
		if strings.HasPrefix(name, "ppt/media/") {
			media++
		}
	}
	oldMedia := 0
	for name := range before {
		if strings.HasPrefix(name, "ppt/media/") {
			oldMedia++
		}
	}
	if media != oldMedia {
		t.Errorf("media parts %d→%d: the old picture should be gone", oldMedia, media)
	}
	sc, err := scanSlide(after[slidePartName(t, data, n)])
	if err != nil {
		t.Fatal(err)
	}
	for _, sh := range sc.shapes {
		if sh.kind == "pic" && sh.box != nil {
			if ratio := float64(sh.box.vcx) / float64(sh.box.vcy); ratio < 0.49 || ratio > 0.51 {
				t.Errorf("frame ratio %.3f, want 0.5 (200x400)", ratio)
			}
			return
		}
	}
	t.Fatal("no picture on the slide")
}

func slidePartName(t *testing.T, data []byte, n int) string {
	t.Helper()
	p, err := openEditPkg(data)
	if err != nil {
		t.Fatal(err)
	}
	part, err := (&pptxEditor{pkg: p}).slidePart(n)
	if err != nil {
		t.Fatal(err)
	}
	return part
}

func TestEditPptxSetChartData(t *testing.T) {
	f := newEditFixture(t)
	n := f.slideOf(t, "覆盖率逐季提升")
	data := f.mustEdit(t, map[string]any{"op": "set_chart_data", "slide": n,
		"categories": []string{"一季度", "二季度", "三季度", "四季度", "次年一季度"},
		"series":     []map[string]any{{"name": "覆盖率(修订)", "values": []float64{97.1, 98.2, 98.6, 99.0, 99.3}}}})

	charts := f.inspect(t, "decks/edited.pptx").Items[n-1].Charts
	if len(charts) != 1 || len(charts[0].Categories) != 5 || charts[0].Series[0].Name != "覆盖率(修订)" {
		t.Fatalf("charts = %+v", charts)
	}
	if v := charts[0].Series[0].Values; len(v) != 5 || v[4] != "99.3" {
		t.Errorf("values = %v", v)
	}
	// The workbook behind "Edit Data" agrees.
	parts := rawParts(t, data)
	for name, body := range parts {
		if !strings.HasPrefix(name, "ppt/embeddings/") {
			continue
		}
		wb, err := excelize.OpenReader(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := wb.GetCellValue("Sheet1", "A6"); v == "次年一季度" {
			if v, _ := wb.GetCellValue("Sheet1", "B6"); v != "99.3" {
				t.Errorf("B6 = %q", v)
			}
			if v, _ := wb.GetCellValue("Sheet1", "B1"); v != "覆盖率(修订)" {
				t.Errorf("B1 = %q", v)
			}
			wb.Close()
			goto shrink
		}
		wb.Close()
	}
	t.Fatal("no embedded workbook carries the new row")

shrink:
	// Fewer rows than before: the leftover cells are cleared.
	f.rel = "decks/edited.pptx"
	data = f.mustEdit(t, map[string]any{"op": "set_chart_data", "slide": n,
		"categories": []string{"甲", "乙"}, "series": []map[string]any{{"name": "x", "values": []float64{1, 2}}}})
	found := false
	for name, body := range rawParts(t, data) {
		if !strings.HasPrefix(name, "ppt/embeddings/") {
			continue
		}
		wb, _ := excelize.OpenReader(bytes.NewReader(body))
		a2, _ := wb.GetCellValue("Sheet1", "A2")
		if b1, _ := wb.GetCellValue("Sheet1", "B1"); a2 == "甲" && b1 == "x" {
			found = true
			for _, cell := range []string{"A4", "B4", "A5", "B5", "A6", "B6"} {
				if v, _ := wb.GetCellValue("Sheet1", cell); v != "" {
					t.Errorf("%s = %q, want cleared", cell, v)
				}
			}
			if v, _ := wb.GetCellValue("Sheet1", "B3"); v != "2" {
				t.Errorf("B3 = %q", v)
			}
		}
		wb.Close()
	}
	if !found {
		t.Error("the edited workbook is missing")
	}
	if c := f.inspect(t, "decks/edited.pptx").Items[n-1].Charts; len(c) != 1 || len(c[0].Categories) != 2 {
		t.Errorf("chart after shrinking = %+v", c)
	}
	if _, err := f.edit(t, map[string]any{"op": "set_chart_data", "slide": n, "categories": []string{"a"},
		"series": []map[string]any{{"name": "x", "values": []float64{1}}, {"name": "y", "values": []float64{2}}}}); err == nil {
		t.Error("a different series count must be refused")
	}
}

func TestEditPptxBackupAndSaveAs(t *testing.T) {
	f := newEditFixture(t)
	raw, err := run(t, ToolEditPptx, f.ts, map[string]any{"relative_path": f.rel, "operations": []map[string]any{
		{"op": "replace_text", "slide": 1, "find": "2026", "replace": "2027"}}})
	if err != nil {
		t.Fatal(err)
	}
	var out editPptxOutput
	_ = json.Unmarshal([]byte(raw), &out)
	if out.Backup == "" || !strings.Contains(out.Backup, ".bak-") {
		t.Fatalf("an in-place edit must leave a backup: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(f.root, filepath.FromSlash(out.Backup))); err != nil {
		t.Error(err)
	}
	if _, err := run(t, ToolEditPptx, f.ts, map[string]any{"relative_path": f.rel, "save_as": f.rel, "operations": []map[string]any{
		{"op": "replace_text", "find": "2027", "replace": "2028"}}}); err == nil {
		t.Error("save_as onto an existing file needs overwrite")
	}
	if _, err := run(t, ToolEditPptx, f.ts, map[string]any{"relative_path": "x.docx", "operations": []map[string]any{{"op": "delete_slide", "slide": 1}}}); err == nil {
		t.Error("a non-pptx path must be refused")
	}
}

func TestEditSectionsFollowTheSlides(t *testing.T) {
	pres := `<p:ext uri="{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"><p14:sectionLst>` +
		`<p14:section name="A" id="{1}"><p14:sldIdLst><p14:sldId id="256"/><p14:sldId id="257"/></p14:sldIdLst></p14:section>` +
		`<p14:section name="B" id="{2}"><p14:sldIdLst><p14:sldId id="258"/></p14:sldIdLst></p14:section>` +
		`<p14:section name="C" id="{3}"><p14:sldIdLst/></p14:section></p14:sectionLst></p:ext>`
	got := editSections(pres, func(l [][]string) [][]string {
		removeID(l, "258")
		insertID(l, "258", "256")
		insertID(l, "300", "")
		return l
	})
	sections := sectionIdsRE.FindAllStringSubmatch(got, -1)
	if len(sections) != 3 {
		t.Fatalf("sections = %d", len(sections))
	}
	var lists []string
	for _, s := range sections {
		var one []string
		for _, m := range p14IdRE.FindAllStringSubmatch(s[0], -1) {
			one = append(one, m[1])
		}
		lists = append(lists, strings.Join(one, ","))
	}
	if strings.Join(lists, "|") != "300,256,258,257||" {
		t.Errorf("sections = %q", lists)
	}
	if !strings.Contains(got, `<p14:section name="C" id="{3}"><p14:sldIdLst/></p14:section>`) {
		t.Error("an empty section must stay")
	}
}

func TestEditPptxOnARealTemplate(t *testing.T) {
	root := t.TempDir()
	ts, err := Tools(Env{Resolve: jailTo(root)})
	if err != nil {
		t.Fatal(err)
	}
	src := mustRead(t, filepath.Join("builtin_tpl", "company.pptx"))
	if err := os.WriteFile(filepath.Join(root, "t.pptx"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := run(t, ToolEditPptx, ts, map[string]any{"relative_path": "t.pptx", "save_as": "o.pptx", "operations": []map[string]any{
		{"op": "duplicate_slide", "slide": 3, "to": 1},
		{"op": "move_slide", "slide": 5, "to": 2},
		{"op": "delete_slide", "slide": 10},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var out editPptxOutput
	_ = json.Unmarshal([]byte(raw), &out)
	if out.Slides != 9 {
		t.Errorf("slides = %d, want 9 (+1 -1)", out.Slides)
	}
	after := mustRead(t, filepath.Join(root, "o.pptx"))
	checkPackage(t, after)
	before, afterParts := rawParts(t, src), rawParts(t, after)
	for name, b := range before {
		if strings.Contains(name, "slideLayout") || strings.Contains(name, "slideMaster") || strings.Contains(name, "theme") || strings.HasPrefix(name, "ppt/media/") {
			if !bytes.Equal(b, afterParts[name]) {
				t.Errorf("%s changed", name)
			}
		}
	}
	if _, err := run(t, ToolInspectPptx, ts, map[string]any{"relative_path": "o.pptx"}); err != nil {
		t.Fatal(err)
	}
}
