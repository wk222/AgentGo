package officedoc

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// slideOrder is the order the schema gives the children of <p:sld>.
var slideOrder = map[string]int{"cSld": 1, "clrMapOvr": 2, "transition": 3, "timing": 4, "extLst": 5}

// transitionKinds are the transitions the generator may write.
var transitionKinds = map[string]bool{"fade": true, "push": true, "wipe": true}

var shapeIDRe = regexp.MustCompile(`<p:cNvPr id="(\d+)"`)

// transitionIssues lists what is wrong with the transitions and animations of every slide of a package: children of
// <p:sld> out of schema order, a transition of a kind the generator does not write, a timing that points at a shape
// the slide does not have, or a build entry for a paragraph range that is not there. Empty means well formed.
func transitionIssues(parts map[string]string) []string {
	var issues []string
	var names []string
	for name := range parts {
		if regexp.MustCompile(`^ppt/slides/slide\d+\.xml$`).MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		body := parts[name]
		ids := map[string]bool{}
		for _, m := range shapeIDRe.FindAllStringSubmatch(body, -1) {
			ids[m[1]] = true
		}
		paras := paragraphsPerShape(body)
		cTnIDs := map[string]bool{}
		spid := ""
		dec := xml.NewDecoder(strings.NewReader(body))
		depth, last := 0, 0
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch el := tok.(type) {
			case xml.StartElement:
				depth++
				switch {
				case depth == 2:
					rank := slideOrder[el.Name.Local]
					if rank == 0 {
						issues = append(issues, fmt.Sprintf("%s: unexpected <%s> in <p:sld>", name, el.Name.Local))
					} else if rank < last {
						issues = append(issues, fmt.Sprintf("%s: <%s> comes after a later element", name, el.Name.Local))
					}
					last = max(last, rank)
				case depth == 3 && last == slideOrder["transition"]:
					if !transitionKinds[el.Name.Local] {
						issues = append(issues, fmt.Sprintf("%s: transition kind <%s> is not one the generator writes", name, el.Name.Local))
					}
				case el.Name.Local == "spTgt":
					for _, a := range el.Attr {
						if a.Name.Local == "spid" {
							spid = a.Value
							if !ids[a.Value] {
								issues = append(issues, fmt.Sprintf("%s: timing points at shape %s, which the slide does not have", name, a.Value))
							}
						}
					}
				case el.Name.Local == "cTn":
					for _, a := range el.Attr {
						if a.Name.Local == "id" {
							if cTnIDs[a.Value] {
								issues = append(issues, fmt.Sprintf("%s: timing node id %s is used twice", name, a.Value))
							}
							cTnIDs[a.Value] = true
						}
					}
				case el.Name.Local == "pRg":
					st, end := attrInt(el, "st"), attrInt(el, "end")
					if n, ok := paras[spid]; ok && (st < 0 || end < st || end >= n) {
						issues = append(issues, fmt.Sprintf("%s: timing shows paragraphs %d-%d of shape %s, which has %d", name, st, end, spid, n))
					}
				case el.Name.Local == "bldP":
					if id := attrStr(el, "spid"); !ids[id] {
						issues = append(issues, fmt.Sprintf("%s: build list names shape %s, which the slide does not have", name, id))
					}
				}
			case xml.EndElement:
				depth--
			}
		}
	}
	return issues
}

func attrStr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func attrInt(el xml.StartElement, name string) int {
	n, err := strconv.Atoi(attrStr(el, name))
	if err != nil {
		return -1
	}
	return n
}

// paragraphsPerShape counts the <a:p> of every shape of a slide, by shape id.
func paragraphsPerShape(body string) map[string]int {
	out := map[string]int{}
	for _, sp := range regexp.MustCompile(`(?s)<p:sp>.*?</p:sp>`).FindAllString(body, -1) {
		m := shapeIDRe.FindStringSubmatch(sp)
		if m != nil {
			out[m[1]] = len(regexp.MustCompile(`<a:p[ >/]`).FindAllString(sp, -1))
		}
	}
	return out
}
func TestTransitionIssuesCatchWhatIsWrong(t *testing.T) {
	ok := `<p:sld><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="a"/></p:nvSpPr></p:sp></p:spTree></p:cSld><p:clrMapOvr/>%s</p:sld>`
	cases := []struct {
		name, tail, want string
	}{
		{"fine", `<p:transition><p:fade/></p:transition>`, ""},
		{"unknown kind", `<p:transition><p:zoom/></p:transition>`, "not one the generator writes"},
		{"timing before transition", `<p:timing/><p:transition><p:fade/></p:transition>`, "after a later element"},
		{"dangling shape", `<p:timing><p:tgtEl><p:spTgt spid="9"/></p:tgtEl></p:timing>`, "shape 9"},
		{"existing shape", `<p:timing><p:tgtEl><p:spTgt spid="2"/></p:tgtEl></p:timing>`, ""},
	}
	for _, c := range cases {
		got := strings.Join(transitionIssues(map[string]string{"ppt/slides/slide1.xml": fmt.Sprintf(ok, c.tail)}), "; ")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: issues = %q, want %q", c.name, got, c.want)
		}
	}
}

func transitionDeck(kind string) map[string]any {
	slides := []map[string]any{
		{"layout": "bullets", "title": "有转场的要点页", "bullets": []string{"甲", "乙"}, "transition": kind},
		{"layout": "bullets", "title": "没有转场的要点页", "bullets": []string{"甲", "乙"}},
		{"layout": "two_column", "title": "两栏", "transition": kind,
			"left": map[string]any{"bullets": []string{"a"}}, "right": map[string]any{"text": "b"}},
		{"layout": "stats", "title": "数字", "transition": kind,
			"stats": []map[string]any{{"value": "1", "label": "x"}, {"value": "2", "label": "y"}}},
		{"layout": "timeline", "title": "时间线", "transition": kind,
			"steps": []map[string]any{{"title": "a"}, {"title": "b"}}},
		{"layout": "section", "title": "章节", "transition": kind},
		{"layout": "chart", "title": "图表", "transition": kind, "chart": map[string]any{"type": "column", "categories": []string{"a", "b"},
			"series": []map[string]any{{"name": "s", "values": []float64{1, 2}}}}},
		{"layout": "svg", "title": "矢量页", "transition": kind, "svg": svgSlideSample},
	}
	rows := make([][]any, 0, 30)
	for i := 0; i < 30; i++ {
		rows = append(rows, []any{fmt.Sprintf("r%d", i), i})
	}
	slides = append(slides, map[string]any{"layout": "table", "title": "长表", "transition": kind, "columns": []string{"a", "b"}, "rows": rows})
	return map[string]any{"relative_path": "t.pptx", "title": "转场", "slides": slides}
}

func TestEveryLayoutCanCarryATransition(t *testing.T) {
	for kind, element := range map[string]string{"fade": "<p:fade/>", "push": `<p:push dir="l"/>`, "wipe": `<p:wipe dir="l"/>`} {
		t.Run(kind, func(t *testing.T) {
			root, ts := newXlsxTools(t)
			raw, err := run(t, ToolCreatePptx, ts, transitionDeck(kind))
			if err != nil {
				t.Fatal(err)
			}
			data := mustRead(t, root+"/t.pptx")
			parts := checkPackage(t, data)
			if issues := transitionIssues(parts); len(issues) != 0 {
				t.Fatalf("%v\n%s", issues, raw)
			}
			want := `</p:clrMapOvr><p:transition spd="med">` + element + `</p:transition></p:sld>`
			withIt, without := 0, 0
			for name, body := range parts {
				if !regexp.MustCompile(`^ppt/slides/slide\d+\.xml$`).MatchString(name) {
					continue
				}
				if strings.HasSuffix(body, want) {
					withIt++
				} else if !strings.Contains(body, "<p:transition") {
					without++
				} else {
					t.Errorf("%s has a transition that is not the one asked for", name)
				}
			}
			// 7 single-slide layouts + the long table, which splits and gives every part the transition.
			if tableSlides := strings.Count(raw, "长表"); withIt != 7+tableSlides {
				t.Errorf("slides with the transition = %d, want %d (7 + %d table parts)", withIt, 7+tableSlides, tableSlides)
			}
			if tableSlides := strings.Count(raw, "长表"); tableSlides < 2 {
				t.Errorf("the long table did not split (%d parts): the split case is not covered", tableSlides)
			}
			// cover + the page that asked for none.
			if without != 2 {
				t.Errorf("slides without a transition = %d, want 2 (cover and the plain page)", without)
			}
		})
	}
}

func TestTransitionNamesAreCheckedAndNoneMeansNone(t *testing.T) {
	for _, name := range []string{"", "none", " None "} {
		if x, err := transitionXML(name); err != nil || x != "" {
			t.Errorf("transitionXML(%q) = %q, %v: want nothing", name, x, err)
		}
	}
	if x, err := transitionXML(" FADE "); err != nil || !strings.Contains(x, "<p:fade/>") {
		t.Errorf("case and spaces must not matter: %q %v", x, err)
	}
	for _, bad := range []string{"zoom", "dissolve", "fade;push"} {
		if _, err := transitionXML(bad); err == nil {
			t.Errorf("transition %q must be refused", bad)
		}
	}

	_, ts := newXlsxTools(t)
	_, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "x.pptx", "title": "T", "slides": []map[string]any{
		{"layout": "bullets", "title": "a", "bullets": []string{"b"}, "transition": "zoom"}}})
	if err == nil || !strings.Contains(err.Error(), "slides[0] (bullets)") || !strings.Contains(err.Error(), "fade, push, wipe") {
		t.Errorf("a bad transition must be refused and name the slide and the choices: %v", err)
	}
}

func TestTransitionOnATemplateSlide(t *testing.T) {
	root, env := tplEnv(t)
	buildCompanyTemplate(t, root, env, "logo.png")
	_, parts := buildOnTemplate(t, env, createPptxInput{Slides: []pptxSlideIn{
		{Layout: "bullets", Title: "第一页", Bullets: []string{"要点"}, Transition: "wipe"},
		{Layout: "bullets", Title: "第二页", Bullets: []string{"要点"}},
	}})
	if issues := transitionIssues(parts); len(issues) != 0 {
		t.Fatal(issues)
	}
	if !strings.HasSuffix(parts["ppt/slides/slide2.xml"], `<p:transition spd="med"><p:wipe dir="l"/></p:transition></p:sld>`) {
		t.Errorf("template slide lost its transition: %.200s", parts["ppt/slides/slide2.xml"])
	}
	if strings.Contains(parts["ppt/slides/slide3.xml"], "<p:transition") {
		t.Error("the plain template slide got a transition")
	}
}

func TestEditingATextKeepsTheTransition(t *testing.T) {
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "t.pptx", "title": "T", "slides": []map[string]any{
		{"layout": "bullets", "title": "旧标题", "bullets": []string{"b"}, "transition": "push"}}}); err != nil {
		t.Fatal(err)
	}
	before, _ := readZipParts(t, mustRead(t, root+"/t.pptx"))
	if !strings.Contains(string(before["ppt/slides/slide2.xml"]), "<p:push") {
		t.Fatal("the transition is not there to begin with")
	}
	if _, err := run(t, ToolEditPptx, ts, map[string]any{"relative_path": "t.pptx", "save_as": "t2.pptx",
		"operations": []map[string]any{{"op": "replace_text", "find": "旧标题", "replace": "新标题"}}}); err != nil {
		t.Fatal(err)
	}
	after, _ := readZipParts(t, mustRead(t, root+"/t2.pptx"))
	s := string(after["ppt/slides/slide2.xml"])
	if !strings.Contains(s, "新标题") || !strings.Contains(s, `<p:transition spd="med"><p:push dir="l"/></p:transition>`) {
		t.Errorf("edit_pptx dropped the transition or did not edit: %.300s", s)
	}
}

// The baseline's transition check must be able to fail, on a missing transition and on a broken timing alike.
func TestTransitionValidCheckCanFail(t *testing.T) {
	root, ts := newXlsxTools(t)
	brief := map[string]any{"relative_path": "t.pptx", "title": "T", "slides": []map[string]any{
		{"layout": "bullets", "title": "有转场的要点页", "bullets": []string{"甲"}, "transition": "fade"}}}
	if _, err := run(t, ToolCreatePptx, ts, brief); err != nil {
		t.Fatal(err)
	}
	data := mustRead(t, root+"/t.pptx")
	asRun := func(data []byte) *deckRun {
		var b map[string]any
		raw, _ := json.Marshal(brief)
		_ = json.Unmarshal(raw, &b)
		return &deckRun{brief: b, data: data}
	}
	if ok, detail := transitionValid(asRun(data)); !ok {
		t.Fatalf("the good deck fails: %s", detail)
	}

	rewrite := func(edit func(name, body string) string) []byte { return rewriteParts(t, data, edit) }
	stripped := rewrite(func(name, body string) string {
		return regexp.MustCompile(`<p:transition.*</p:transition>`).ReplaceAllString(body, "")
	})
	if ok, detail := transitionValid(asRun(stripped)); ok || !strings.Contains(detail, "1 pages ask for a transition, 0 have one") {
		t.Errorf("a page that lost its transition passed: %v %s", ok, detail)
	}
	dangling := rewrite(func(name, body string) string {
		return strings.Replace(body, "</p:transition></p:sld>", `</p:transition><p:timing><p:tnLst><p:par><p:cTn id="1"><p:childTnLst><p:set><p:cBhvr><p:tgtEl><p:spTgt spid="999"/></p:tgtEl></p:cBhvr></p:set></p:childTnLst></p:cTn></p:par></p:tnLst></p:timing></p:sld>`, 1)
	})
	if ok, detail := transitionValid(asRun(dangling)); ok || !strings.Contains(detail, "shape 999") {
		t.Errorf("a timing that points at a missing shape passed: %v %s", ok, detail)
	}
}

// rewriteParts writes the package again with every part passed through edit.
func rewriteParts(t *testing.T, data []byte, edit func(name, body string) string) []byte {
	t.Helper()
	parts, _ := packageIssues(data)
	names := make([]string, 0, len(parts))
	for n := range parts {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { // [Content_Types].xml first, as the package wants
		return names[i] == "[Content_Types].xml" || (names[j] != "[Content_Types].xml" && names[i] < names[j])
	})
	var files []pkgFile
	for _, n := range names {
		files = append(files, pkgFile{n, []byte(edit(n, parts[n]))})
	}
	out, err := zipFiles(files, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRevealStepsCheckCanFail(t *testing.T) {
	root, ts := newXlsxTools(t)
	brief := map[string]any{"relative_path": "t.pptx", "title": "T", "slides": []map[string]any{
		{"layout": "bullets", "title": "逐条出现的要点页", "bullets": []string{"甲", "乙", "丙"}, "reveal": "by_click"}}}
	if _, err := run(t, ToolCreatePptx, ts, brief); err != nil {
		t.Fatal(err)
	}
	data := mustRead(t, root+"/t.pptx")
	asRun := func(data []byte) *deckRun {
		var b map[string]any
		raw, _ := json.Marshal(brief)
		_ = json.Unmarshal(raw, &b)
		return &deckRun{brief: b, data: data}
	}
	if ok, detail := transitionValid(asRun(data)); !ok || !strings.Contains(detail, "3 reveal steps asked, 3 found") {
		t.Fatalf("the good deck: %v %s", ok, detail)
	}
	stripped := rewriteParts(t, data, func(name, body string) string {
		return regexp.MustCompile(`<p:timing>.*</p:timing>`).ReplaceAllString(body, "")
	})
	if ok, detail := transitionValid(asRun(stripped)); ok || !strings.Contains(detail, "3 reveal steps asked, 0 found") {
		t.Errorf("a deck without its animations passed: %v %s", ok, detail)
	}
}
