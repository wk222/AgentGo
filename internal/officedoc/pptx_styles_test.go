package officedoc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func styledShape(t *testing.T, styles []pptxShapeStyle, name string) pptxShapeStyle {
	t.Helper()
	for _, s := range styles {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no shape named %q in %+v", name, styles)
	return pptxShapeStyle{}
}

// styles is opt-in: without it the answer stays as short as it was.
func TestInspectPptxStylesAreOptIn(t *testing.T) {
	root, ts := newXlsxTools(t)
	data, err := os.ReadFile(filepath.Join("testdata", "python-pptx.pptx"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.pptx"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := run(t, ToolInspectPptx, ts, map[string]any{"relative_path": "other.pptx"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := inspect(t, ts, map[string]any{"relative_path": "other.pptx"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range out.Items {
		if len(it.Styles) != 0 {
			t.Errorf("slide %d reports styles without being asked", it.N)
		}
	}
	if want := `"styles"`; contains(raw, want) {
		t.Errorf("the default answer should not mention %s: %s", want, raw)
	}
}

// A deck that states nothing about its look still answers with real numbers:
// the placeholder geometry comes from the layout or the master, the sizes,
// colours and typefaces from the master's text styles and the theme.
func TestInspectPptxStylesResolveTheInheritedLook(t *testing.T) {
	root, ts := newXlsxTools(t)
	data, err := os.ReadFile(filepath.Join("testdata", "python-pptx.pptx"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.pptx"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := inspect(t, ts, map[string]any{"relative_path": "other.pptx", "styles": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 4 {
		t.Fatalf("items = %d, want 4", len(out.Items))
	}

	// Slide 2 leaves every placeholder empty: geometry from the master, text
	// style from the master's titleStyle (44 pt, centred, tx1) and bodyStyle.
	title := styledShape(t, out.Items[1].Styles, "Title 1")
	if title.Placeholder != "title" || title.BoxFrom != "master" || title.BoxPx != "x=64 y=38 w=1152 h=160" {
		t.Errorf("title = %+v", title)
	}
	if len(title.Paras) != 1 || title.Paras[0].Align != "center" {
		t.Fatalf("title paragraphs = %+v", title.Paras)
	}
	if run := title.Paras[0].Runs[0]; run.Text != "要点页" || run.SizePt != 44 || run.Color != "#000000" || run.Font != "Calibri" {
		t.Errorf("title run = %+v", run)
	}

	body := styledShape(t, out.Items[1].Styles, "Content Placeholder 2")
	if body.Placeholder != "object#1" || body.BoxFrom != "master" || body.BoxPx != "x=64 y=224 w=1152 h=634" {
		t.Errorf("body = %+v", body)
	}
	if len(body.Paras) != 3 {
		t.Fatalf("body paragraphs = %+v", body.Paras)
	}
	if p := body.Paras[0]; p.Level != 0 || !p.Bullet || p.Align != "left" || p.Runs[0].SizePt != 32 {
		t.Errorf("first point = %+v", p)
	}
	if p := body.Paras[1]; p.Level != 1 || p.Runs[0].SizePt != 28 || p.Runs[0].Text != "子点 A" {
		t.Errorf("sub point = %+v", p)
	}

	// Slide 3 carries a table and a chart: both are placed shapes.
	var table, chart pptxShapeStyle
	for _, s := range out.Items[2].Styles {
		switch s.Kind {
		case "table":
			table = s
		case "chart":
			chart = s
		}
	}
	if table.BoxPx == "" || chart.BoxPx == "" {
		t.Errorf("table %+v chart %+v", table, chart)
	}
}

// Our own decks state everything, so their look is read straight off the shapes.
func TestInspectPptxStylesOfAGeneratedDeck(t *testing.T) {
	root, _, _ := buildSampleDeck(t)
	ts, err := Tools(Env{Resolve: jailTo(root)})
	if err != nil {
		t.Fatal(err)
	}
	out, err := inspect(t, ts, map[string]any{"relative_path": "decks/review.pptx", "styles": true, "slides": "2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 {
		t.Fatalf("items = %+v", out.Items)
	}
	styles := out.Items[0].Styles
	for _, s := range styles {
		if s.BoxFrom != "shape" || s.BoxPx == "" {
			t.Errorf("our own shapes state their geometry: %+v", s)
		}
	}
	title := styledShape(t, styles, "Title")
	run := title.Paras[0].Runs[0]
	if !run.Bold || run.SizePt != 36 || run.Color != "#0B4F8A" || run.EAFont != "Microsoft YaHei" {
		t.Errorf("title run = %+v", run)
	}
	// A bullet that mixes a plain lead-in with a bold number keeps both runs.
	content := styledShape(t, styles, "Content")
	if len(content.Paras) == 0 || len(content.Paras[0].Runs) != 3 || !content.Paras[0].Runs[1].Bold ||
		content.Paras[0].Runs[1].Text != "98.6%" || !content.Paras[0].Bullet {
		t.Errorf("first bullet = %+v", content.Paras)
	}
	if deco := styledShape(t, styles, "Deco rule"); deco.Fill != "#FF8F1F" || deco.Geometry != "rect" {
		t.Errorf("decoration = %+v", deco)
	}
}

// A shape inside a group is placed through the group's own coordinate space.
func TestInspectPptxStylesPlaceShapesInsideAGroup(t *testing.T) {
	root, _, data := buildSampleDeck(t)
	grouped := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree>
<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>
<p:grpSp><p:nvGrpSpPr><p:cNvPr id="2" name="Group 1"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="9144000" cy="4572000"/><a:chOff x="0" y="0"/><a:chExt cx="4572000" cy="2286000"/></a:xfrm></p:grpSpPr>
<p:sp><p:nvSpPr><p:cNvPr id="3" name="Card"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="914400" y="457200"/><a:ext cx="914400" cy="457200"/></a:xfrm><a:prstGeom prst="roundRect"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="1F4E79"/></a:solidFill></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr sz="1800" b="1"><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></a:rPr><a:t>卡片</a:t></a:r></a:p></p:txBody></p:sp>
</p:grpSp>
</p:spTree></p:cSld></p:sld>`
	bad := rewriteZip(t, data, func(name string, b []byte) []byte {
		if name == "ppt/slides/slide2.xml" {
			return []byte(grouped)
		}
		return b
	})
	if err := os.WriteFile(filepath.Join(root, "decks", "group.pptx"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	ts, err := Tools(Env{Resolve: jailTo(root)})
	if err != nil {
		t.Fatal(err)
	}
	out, err := inspect(t, ts, map[string]any{"relative_path": "decks/group.pptx", "styles": true, "slides": "2"})
	if err != nil {
		t.Fatal(err)
	}
	styles := out.Items[0].Styles
	// The group is 10 x 5 in; its child space is 5 x 2.5 in, so the card at
	// (1, 0.5) in with size 1 x 0.5 in lands at (2, 1) in with size 2 x 1 in.
	if g := styledShape(t, styles, "Group 1"); g.Kind != "group" || g.BoxPx != "x=0 y=0 w=960 h=480" {
		t.Errorf("group = %+v", g)
	}
	card := styledShape(t, styles, "Card")
	if card.BoxPx != "x=192 y=96 w=192 h=96" || card.Geometry != "roundRect" || card.Fill != "#1F4E79" {
		t.Errorf("card = %+v", card)
	}
	if run := card.Paras[0].Runs[0]; run.Text != "卡片" || run.SizePt != 18 || !run.Bold || run.Color != "#FFFFFF" {
		t.Errorf("card run = %+v", run)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A shape with far more runs than a model can use is cut off, and the answer
// says how many were left out instead of quietly dropping them.
func TestInspectPptxStylesCapTheRunsOfOneShape(t *testing.T) {
	root, _, data := buildSampleDeck(t)
	var runs strings.Builder
	for i := 0; i < 80; i++ {
		bold := "0"
		if i%2 == 0 {
			bold = "1"
		}
		fmt.Fprintf(&runs, `<a:r><a:rPr sz="1400" b="%s"/><a:t>片段%d</a:t></a:r>`, bold, i)
	}
	crowded := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree>
<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>
<p:sp><p:nvSpPr><p:cNvPr id="2" name="Crowded"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="457200" y="457200"/><a:ext cx="8229600" cy="4572000"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p>` + runs.String() + `</a:p></p:txBody></p:sp>
</p:spTree></p:cSld></p:sld>`
	bad := rewriteZip(t, data, func(name string, b []byte) []byte {
		if name == "ppt/slides/slide2.xml" {
			return []byte(crowded)
		}
		return b
	})
	if err := os.WriteFile(filepath.Join(root, "decks", "crowded.pptx"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	ts, err := Tools(Env{Resolve: jailTo(root)})
	if err != nil {
		t.Fatal(err)
	}
	out, err := inspect(t, ts, map[string]any{"relative_path": "decks/crowded.pptx", "styles": true, "slides": "2"})
	if err != nil {
		t.Fatal(err)
	}
	shape := styledShape(t, out.Items[0].Styles, "Crowded")
	if got := len(shape.Paras[0].Runs); got != maxRunsPerShape {
		t.Errorf("runs = %d, want %d", got, maxRunsPerShape)
	}
	if !contains(strings.Join(out.Notes, "\n"), "20 more text runs not listed") {
		t.Errorf("notes = %v", out.Notes)
	}
}
