package officedoc

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestRevealGroupsAreOnePerParagraphAndRefuseSubPoints(t *testing.T) {
	got, err := revealGroups(bulletParas([]string{"一", "二", "三"}, 20, palettes["blue"]))
	if want := [][2]int{{0, 0}, {1, 1}, {2, 2}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %v, %v, want %v", got, err, want)
	}
	for name, bullets := range map[string][]string{
		"a sub-point under a point":           {"一", "- 一甲", "二"},
		"a list that starts with a sub-point": {"- 甲", "乙"},
	} {
		if _, err := revealGroups(bulletParas(bullets, 20, palettes["blue"])); err == nil || !strings.Contains(err.Error(), "sub-points") {
			t.Errorf("%s must be refused and say why: %v", name, err)
		}
	}
}

// longPoint is a point of three lines, so a page of three is a full page and keeps its one text box.
func longPoint(lead string) string {
	return lead + "：命中率低是首屏慢的主要原因，过期策略和回源方式都要改，不是简单扩容就能解决的问题，需要分三步上线并逐步放量"
}

func revealDeck(extra map[string]any) map[string]any {
	slide := map[string]any{"layout": "bullets", "title": "逐条出现的要点页", "reveal": "by_click",
		"bullets": []string{longPoint("第一点"), longPoint("第二点"), longPoint("第三点")}}
	for k, v := range extra {
		slide[k] = v
	}
	return map[string]any{"relative_path": "r.pptx", "title": "T", "slides": []map[string]any{
		slide, {"layout": "bullets", "title": "不逐条的要点页", "bullets": []string{"甲", "乙"}}}}
}

func TestBulletsRevealOnePointPerClick(t *testing.T) {
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, revealDeck(map[string]any{"transition": "fade"})); err != nil {
		t.Fatal(err)
	}
	parts := checkPackage(t, mustRead(t, root+"/r.pptx"))
	if issues := transitionIssues(parts); len(issues) != 0 {
		t.Fatal(issues)
	}
	s2, s3 := parts["ppt/slides/slide2.xml"], parts["ppt/slides/slide3.xml"]
	if strings.Contains(s3, "<p:timing") {
		t.Error("the plain slide got an animation")
	}
	if !strings.Contains(s2, `</p:transition><p:timing>`) {
		t.Errorf("the timing must follow the transition: %.200s", s2[len(s2)-300:])
	}
	ranges := regexp.MustCompile(`<p:pRg st="(\d+)" end="(\d+)"/>`).FindAllStringSubmatch(s2, -1)
	var got []string
	for _, m := range ranges {
		got = append(got, m[1]+"-"+m[2])
	}
	if !reflect.DeepEqual(got, []string{"0-0", "1-1", "2-2"}) {
		t.Errorf("steps = %v, want one per point: 0-0 1-1 2-2", got)
	}
	if n := strings.Count(s2, `nodeType="clickEffect"`); n != 3 {
		t.Errorf("click effects = %d, want 3", n)
	}
	if !strings.Contains(s2, `<p:bldP spid="3" grpId="0" build="p"/>`) && !regexp.MustCompile(`<p:bldP spid="\d+" grpId="0" build="p"/>`).MatchString(s2) {
		t.Errorf("no build entry for the list: %s", s2[strings.Index(s2, "<p:bldLst>"):])
	}
	// The effects target the shape that holds the bullets and no other.
	target := regexp.MustCompile(`<p:spTgt spid="(\d+)">`).FindStringSubmatch(s2)[1]
	if !regexp.MustCompile(`<p:cNvPr id="` + target + `" name="Content"`).MatchString(s2) {
		t.Errorf("the effects point at shape %s, which is not the bullet list", target)
	}
}

func TestRevealIsOnlyForBulletsAndOnlyByClick(t *testing.T) {
	_, ts := newXlsxTools(t)
	cases := map[string]map[string]any{
		"unknown value":   {"reveal": "by_word"},
		"with sub-points": {"bullets": []string{"一", "- 一甲"}},
		"on a table":      {"layout": "table", "columns": []string{"a"}, "rows": [][]any{{"1"}}, "bullets": nil},
		"on stats":        {"layout": "stats", "stats": []map[string]any{{"value": "1", "label": "a"}, {"value": "2", "label": "b"}}, "bullets": nil},
	}
	for name, extra := range cases {
		_, err := run(t, ToolCreatePptx, ts, revealDeck(extra))
		if err == nil || !strings.Contains(err.Error(), "reveal") || !strings.Contains(err.Error(), "slides[0]") {
			t.Errorf("%s must be refused and name the slide: %v", name, err)
		}
	}
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, revealDeck(map[string]any{"reveal": "none"})); err != nil {
		t.Fatal(err)
	}
	parts, _ := packageIssues(mustRead(t, root+"/r.pptx"))
	for n, body := range parts {
		if strings.Contains(body, "<p:timing") {
			t.Errorf("reveal none still wrote an animation into %s", n)
		}
	}
}

func TestRevealOnATemplateSlide(t *testing.T) {
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	_, parts := buildOnTemplate(t, env, createPptxInput{Slides: []pptxSlideIn{
		{Layout: "bullets", Title: "第一页", Bullets: []string{"甲", "乙"}, Reveal: "by_click", Transition: "push"},
	}})
	if issues := transitionIssues(parts); len(issues) != 0 {
		t.Fatal(issues)
	}
	if n := strings.Count(parts["ppt/slides/slide2.xml"], `nodeType="clickEffect"`); n != 2 {
		t.Errorf("click effects = %d, want 2", n)
	}
}

func TestRevealIssuesCatchABrokenTiming(t *testing.T) {
	good := `<p:sld><p:cSld><p:spTree>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="a"/></p:nvSpPr><p:txBody><a:p/><a:p/></p:txBody></p:sp></p:spTree></p:cSld><p:clrMapOvr/>%s</p:sld>`
	timing := func(spid, st, end, id2, bld string) string {
		return `<p:timing><p:tnLst><p:par><p:cTn id="1"><p:childTnLst><p:par><p:cTn id="` + id2 + `"><p:childTnLst><p:set><p:cBhvr><p:tgtEl><p:spTgt spid="` + spid +
			`"><p:txEl><p:pRg st="` + st + `" end="` + end + `"/></p:txEl></p:spTgt></p:tgtEl></p:cBhvr></p:set></p:childTnLst></p:cTn></p:par></p:childTnLst></p:cTn></p:par></p:tnLst>` +
			`<p:bldLst><p:bldP spid="` + bld + `" grpId="0" build="p"/></p:bldLst></p:timing>`
	}
	cases := []struct{ name, tail, want string }{
		{"fine", timing("2", "0", "1", "2", "2"), ""},
		{"past the last paragraph", timing("2", "0", "2", "2", "2"), "paragraphs 0-2 of shape 2, which has 2"},
		{"end before start", timing("2", "1", "0", "2", "2"), "paragraphs 1-0"},
		{"node id reused", timing("2", "0", "1", "1", "2"), "timing node id 1 is used twice"},
		{"build entry for nothing", timing("2", "0", "1", "2", "7"), "build list names shape 7"},
	}
	for _, c := range cases {
		got := strings.Join(transitionIssues(map[string]string{"ppt/slides/slide1.xml": strings.Replace(good, "%s", c.tail, 1)}), "; ")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: issues = %q, want %q", c.name, got, c.want)
		}
	}
}

// wps-reveal-flat-timing.xml is the <p:timing> WPS 12.8 wrote itself when "Appear, by first-level paragraph, on
// click" was applied to a three-point list without sub-points (shape id 7). What we write must be the same bytes.
func TestRevealTimingIsTheSameBytesWPSWritesForAFlatList(t *testing.T) {
	golden, err := os.ReadFile("testdata/wps-reveal-flat-timing.xml")
	if err != nil {
		t.Fatal(err)
	}
	groups, err := revealGroups(bulletParas([]string{"一", "二", "三"}, 20, palettes["blue"]))
	if err != nil {
		t.Fatal(err)
	}
	if got := revealTimingXML(7, groups); got != string(golden) {
		t.Fatalf("timing differs from WPS's own (%d vs %d bytes)", len(got), len(golden))
	}
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, revealDeck(nil)); err != nil {
		t.Fatal(err)
	}
	s2 := checkPackage(t, mustRead(t, root+"/r.pptx"))["ppt/slides/slide2.xml"]
	made := regexp.MustCompile(`<p:timing>.*</p:timing>`).FindString(s2)
	if got := regexp.MustCompile(`spid="\d+"`).ReplaceAllString(made, `spid="7"`); got != string(golden) {
		t.Errorf("the timing in a generated deck differs from WPS's own (%d vs %d bytes)", len(got), len(golden))
	}
}
