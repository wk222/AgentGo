package officedoc

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// qualityDeck makes a small deck with a picture, a free-form body and a few bullet pages from create_pptx.
func qualityDeck(t *testing.T, extra ...map[string]any) []byte {
	t.Helper()
	root, ts := newXlsxTools(t)
	if err := copyDir(filepath.Join(baselineDir, "assets"), filepath.Join(root, "assets")); err != nil {
		t.Fatal(err)
	}
	slides := []map[string]any{
		{"layout": "bullets", "title": "缓存命中率只有 62%，是首屏慢的主要原因", "bullets": []string{"命中率 62%，低于目标 90%", "过期策略一刀切", "回源没有合并请求"}},
		{"layout": "image", "title": "三层缓存让热点请求不再回到源站", "image": "assets/arch.png", "caption": "缓存分层"},
		{"layout": "two_column", "title": "问题出在过期策略和回源方式，不在容量",
			"left":  map[string]any{"heading": "现状", "bullets": []string{"统一 TTL 10 分钟", "回源并发不限"}},
			"right": map[string]any{"heading": "改后", "bullets": []string{"按热度分级 TTL", "回源合并"}}},
	}
	for _, e := range extra {
		slides = append(slides, e)
	}
	if _, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "q.pptx", "title": "质量检查", "slides": slides}); err != nil {
		t.Fatal(err)
	}
	return mustRead(t, root+"/q.pptx")
}

// mutate rewrites the XML parts of a deck and keeps every other file of the package, pictures included.
func mutate(t *testing.T, data []byte, edit func(name, body string) string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, ".xml") {
			b = []byte(edit(f.Name, string(b)))
		}
		w, _ := zw.Create(f.Name)
		w.Write(b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func findingsOf(t *testing.T, data []byte, check func(*qDeck) []qFinding) []string {
	t.Helper()
	d, err := analyzeDeck(data)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range check(d) {
		out = append(out, f.String())
	}
	return out
}

func wantFinding(t *testing.T, what string, got []string, part string) {
	t.Helper()
	for _, g := range got {
		if strings.Contains(g, part) {
			return
		}
	}
	t.Errorf("%s: no finding with %q in %q", what, part, got)
}

const overBox = `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom>%s</p:spPr>` +
	`<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="zh-CN" sz="2000"/><a:t>压在上面的字</a:t></a:r></a:p></p:txBody></p:sp>`

func sprintOver(id int, name string, x, y, cx, cy int, fill string) string {
	return fmt.Sprintf(overBox, id, name, x, y, cx, cy, fill)
}

func addShape(body, xml string) string {
	return strings.Replace(body, "</p:spTree>", xml+"</p:spTree>", 1)
}

func isSlide(name string) bool {
	return strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml")
}

func TestQualityChecksPassAGeneratedDeck(t *testing.T) {
	data := qualityDeck(t)
	for name, check := range map[string]func(*qDeck) []qFinding{
		"image": imageProblems, "color": colorProblems, "overlap": overlapProblems, "hierarchy": hierarchyProblems,
	} {
		if got := findingsOf(t, data, check); len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
	d, _ := analyzeDeck(data)
	imageProblems(d)
	if !d.hasPictures() || d.unmeasured != 0 {
		t.Errorf("the picture should be measured: pictures %v, unmeasured %d", d.hasPictures(), d.unmeasured)
	}
}

func TestImageCheckCatchesStretchingAndCoveredPictures(t *testing.T) {
	data := qualityDeck(t)
	picExt := regexp.MustCompile(`(?s)(<p:pic>.*?<a:ext cx="\d+" cy=")(\d+)(")`)
	stretched := mutate(t, data, func(name, body string) string {
		if !isSlide(name) {
			return body
		}
		return picExt.ReplaceAllStringFunc(body, func(m string) string {
			p := picExt.FindStringSubmatch(m)
			return p[1] + "1000000" + p[3]
		})
	})
	wantFinding(t, "stretched picture", findingsOf(t, stretched, imageProblems), "stretched")

	covered := mutate(t, data, func(name, body string) string {
		if !isSlide(name) || !strings.Contains(body, "<p:pic>") {
			return body
		}
		return addShape(body, sprintOver(90, "Over", 0, 0, 12192000, 6858000, ""))
	})
	wantFinding(t, "text on the picture", findingsOf(t, covered, imageProblems), "covers")
}

func TestColorCheckCatchesLowContrastAndTooManyColours(t *testing.T) {
	data := qualityDeck(t)
	pale := mutate(t, data, func(name, body string) string {
		if !isSlide(name) {
			return body
		}
		return strings.ReplaceAll(body, `<a:srgbClr val="1F2937"/>`, `<a:srgbClr val="E5E7EB"/>`)
	})
	wantFinding(t, "pale text", findingsOf(t, pale, colorProblems), "contrast")

	loud := mutate(t, data, func(name, body string) string {
		if !isSlide(name) || !strings.Contains(body, "Title") {
			return body
		}
		for i, c := range []string{"FF0000", "00FF00", "8000FF", "FFFF00", "00FFFF"} {
			body = addShape(body, sprintOver(100+i, "Chip", 100000*(i+1), 6300000, 80000, 80000, `<a:solidFill><a:srgbClr val="`+c+`"/></a:solidFill>`))
		}
		return body
	})
	wantFinding(t, "five colours", findingsOf(t, loud, colorProblems), "colour families")
}

func TestOverlapCheckCatchesCollisionsAndOverflow(t *testing.T) {
	data := qualityDeck(t)
	crowded := mutate(t, data, func(name, body string) string {
		if !isSlide(name) || strings.Contains(body, "<p:pic>") {
			return body
		}
		body = addShape(body, sprintOver(110, "A", 1000000, 2000000, 4000000, 1000000, ""))
		return addShape(body, sprintOver(111, "B", 2000000, 2200000, 4000000, 1000000, ""))
	})
	wantFinding(t, "two boxes on each other", findingsOf(t, crowded, overlapProblems), "overlap")

	spilled := mutate(t, data, func(name, body string) string {
		if !isSlide(name) {
			return body
		}
		return addShape(body, sprintOver(112, "Spill", 11000000, 2000000, 3000000, 500000, ""))
	})
	wantFinding(t, "a box past the edge", findingsOf(t, spilled, overlapProblems), "edge")
}

func TestHierarchyCheckCatchesFlatTitlesAndRepeatedPages(t *testing.T) {
	data := qualityDeck(t)
	flat := mutate(t, data, func(name, body string) string {
		return regexp.MustCompile(`sz="(3600|3200|3000|2800)"`).ReplaceAllString(body, `sz="2200"`)
	})
	wantFinding(t, "the title as small as the text", findingsOf(t, flat, hierarchyProblems), "times larger")

	var same []map[string]any
	for i := 0; i < 7; i++ {
		same = append(same, map[string]any{"layout": "bullets", "title": "第" + string(rune('一'+i)) + "页要点各自写出一条结论", "bullets": []string{longPoint("甲"), longPoint("乙"), longPoint("丙")}})
	}
	repeated := qualityDeck(t, same...)
	wantFinding(t, "bullets page after bullets page", findingsOf(t, repeated, hierarchyProblems), "built the same way")

	bare := &qDeck{slideW: 12192000, slideH: 6858000}
	for i := 1; i <= 8; i++ {
		bare.slides = append(bare.slides, qSlide{n: i, bg: "#FFFFFF"})
		if i%3 == 0 { // keep the runs short so only the variety is wrong
			bare.slides[i-1].bg = "#000000"
		}
	}
	var got []string
	for _, f := range hierarchyProblems(bare) {
		got = append(got, f.String())
	}
	wantFinding(t, "eight slides built in two ways", got, "different slide constructions")
}

func TestPageCheckJudgesTheRenderedPicture(t *testing.T) {
	page := func(paint func(img *image.RGBA)) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 960, 540))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		paint(img)
		return img
	}
	fill := func(img *image.RGBA, r image.Rectangle, c color.RGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
	dark := color.RGBA{30, 40, 60, 255}
	balanced := page(func(img *image.RGBA) {
		fill(img, image.Rect(40, 40, 920, 100), dark)   // title
		fill(img, image.Rect(40, 140, 440, 480), dark)  // left block
		fill(img, image.Rect(500, 140, 920, 480), dark) // right block
	})
	if got, ok := pageProblems(3, balanced); !ok || len(got) > 0 {
		t.Errorf("a balanced page: %v %v", ok, got)
	}
	empty := page(func(img *image.RGBA) { fill(img, image.Rect(40, 40, 400, 100), dark) })
	got, _ := pageProblems(3, empty)
	if len(got) != 2 {
		t.Errorf("an almost empty page should be both sparse and have a big empty block: %v", got)
	}
	half := page(func(img *image.RGBA) {
		fill(img, image.Rect(40, 40, 920, 100), dark)
		fill(img, image.Rect(40, 140, 300, 480), dark)
	})
	got, _ = pageProblems(3, half)
	wantFinding(t, "the right half empty", findingsStrings(got), "empty block")
	full := page(func(img *image.RGBA) { fill(img, img.Bounds(), dark) })
	if got, _ := pageProblems(3, full); len(got) != 2 {
		t.Errorf("one flat colour is an empty page whatever the colour: %v", got)
	}
	noisy := page(func(img *image.RGBA) {
		for y := 0; y < 540; y++ {
			for x := 0; x < 960; x++ {
				if (x/6+y/6)%2 == 0 {
					img.SetRGBA(x, y, dark)
				}
			}
		}
	})
	got, _ = pageProblems(3, noisy)
	wantFinding(t, "a page covered edge to edge", findingsStrings(got), "covered")
}

func findingsStrings(fs []qFinding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.String())
	}
	return out
}

func TestContrastRatioMatchesWCAG(t *testing.T) {
	if got := contrastRatio("#000000", "#FFFFFF"); got < 20.9 || got > 21.1 {
		t.Errorf("black on white = %.2f, want 21", got)
	}
	if got := contrastRatio("#767676", "#FFFFFF"); got < 4.5 || got > 4.6 {
		t.Errorf("#767676 on white = %.2f, want 4.54", got)
	}
}

func TestCreatePptxReturnsADesignReview(t *testing.T) {
	create := func(slides []map[string]any) createPptxOutput {
		_, ts := newXlsxTools(t)
		raw, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "r.pptx", "title": "评审", "slides": slides})
		if err != nil {
			t.Fatal(err)
		}
		var out createPptxOutput
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	good := create([]map[string]any{
		{"layout": "bullets", "title": "缓存命中率只有 62%，是首屏慢的主要原因", "bullets": []string{"命中率 62%，低于目标 90%", "过期策略一刀切", "回源没有合并请求"}},
		{"layout": "two_column", "title": "问题出在过期策略和回源方式，不在容量",
			"left": map[string]any{"heading": "现状", "bullets": []string{"统一 TTL 10 分钟"}}, "right": map[string]any{"heading": "改后", "bullets": []string{"按热度分级 TTL"}}},
	})
	if len(good.Review) != 0 {
		t.Errorf("a plain deck got a review: %q", good.Review)
	}
	var same []map[string]any
	for i := 0; i < 5; i++ {
		same = append(same, map[string]any{"layout": "bullets", "title": "第" + string(rune('一'+i)) + "页要点各自写出一条结论", "bullets": []string{longPoint("甲"), longPoint("乙"), longPoint("丙")}})
	}
	bad := create(same)
	if len(bad.Review) == 0 || !strings.Contains(strings.Join(bad.Review, "\n"), "built the same way") {
		t.Errorf("five bullet pages in a row got no review: %q", bad.Review)
	}
}
