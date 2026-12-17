package officedoc

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func shapesNamed(s qSlide, prefix string) []qShape {
	var out []qShape
	for _, sh := range s.shapes {
		if strings.HasPrefix(sh.Name, prefix) {
			out = append(out, sh)
		}
	}
	return out
}

func lastSlide(t *testing.T, data []byte) qSlide {
	t.Helper()
	d, err := analyzeDeck(data)
	if err != nil {
		t.Fatal(err)
	}
	return d.slides[len(d.slides)-1]
}

func TestBulletGroupsKeepSubPointsWithTheirPoint(t *testing.T) {
	got := bulletGroups([]string{"甲", "- 甲一", " ", "乙", "- 乙一", "- 乙二", "丙"})
	want := [][]string{{"甲", "- 甲一"}, {"乙", "- 乙一", "- 乙二"}, {"丙"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if got := bulletGroups([]string{"- 无主的子点", "乙"}); len(got) != 2 {
		t.Errorf("a sub point with no point before it starts its own group: %q", got)
	}
}

// Two to four short points leave most of the page empty as one text box at the top; they go on cards spread over the
// body area, and the page passes every check the other pages do.
func TestSparseBulletsPageUsesCardsThatFillTheBody(t *testing.T) {
	data := qualityDeck(t, map[string]any{"layout": "bullets", "title": "需要评审会今天决定两件事",
		"bullets": []string{"同意在第 4 周启动一个区域的灰度", "批准区域共享缓存所需的 6 台服务器预算", "- 预算 18 万元，已含三年维保"}})
	s := lastSlide(t, data)
	cards := shapesNamed(s, "Point ")
	if len(cards) != 2 {
		t.Fatalf("want one card per point, got %d: %+v", len(cards), s.shapes)
	}
	if len(shapesNamed(s, "Content")) != 0 {
		t.Error("a card page has no single body box")
	}
	if !strings.Contains(cards[1].text(), "预算 18 万元") {
		t.Errorf("the sub point belongs on its point's card: %q", cards[1].text())
	}
	if p := cards[1].Paras; len(p) != 2 || p[0].Bullet || !p[1].Bullet {
		t.Errorf("a card's point has no bullet (the bar marks it), its sub point keeps one: %+v", p)
	}
	top, bottom := cards[0].box.y, cards[1].box.y+cards[1].box.h
	title := shapesNamed(s, "Title")[0].box
	if above, below := top-(title.y+title.h), 6.93*96-bottom; above >= below || above < 60 {
		t.Errorf("the cards sit at the optical centre, off the title and above the middle: %.0f px above, %.0f px below", above, below)
	}
	if span := (bottom - top) / 720; span < 0.3 {
		t.Errorf("the cards cover %.0f%% of the page height, want at least 30%%", span*100)
	}
	for name, check := range map[string]func(*qDeck) []qFinding{
		"image": imageProblems, "color": colorProblems, "overlap": overlapProblems, "hierarchy": hierarchyProblems,
	} {
		if got := findingsOf(t, data, check); len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFullBulletsPageKeepsOneBodyBox(t *testing.T) {
	long := "缓存命中率只有六成，首屏时间因此居高不下，其余请求全部回源，源站压力和带宽成本一起上升"
	data := qualityDeck(t, map[string]any{"layout": "bullets", "title": "要点比较多的一页", "bullets": []string{long, long, long, long, long}})
	s := lastSlide(t, data)
	if len(shapesNamed(s, "Point ")) != 0 || len(shapesNamed(s, "Content")) != 1 {
		t.Errorf("a page that fills the body stays one text box: %+v", s.shapes)
	}
}

// A page with a single point, or points that already take the body, stays a text box.
func TestSparsePagesThatCannotBeCardsStayPlain(t *testing.T) {
	for name, in := range map[string]map[string]any{
		"one point":  {"layout": "bullets", "title": "只有一条的要点", "bullets": []string{"甲"}},
		"five short": {"layout": "bullets", "title": "五条很短的要点", "bullets": []string{"甲", "乙", "丙", "丁", "戊"}},
	} {
		s := lastSlide(t, qualityDeck(t, in))
		if len(shapesNamed(s, "Point ")) != 0 || len(shapesNamed(s, "Content")) != 1 {
			t.Errorf("%s: %+v", name, s.shapes)
		}
	}
}

// cardsDeck makes a deck of nothing but the given bullets pages and returns the XML of each slide after the cover.
func cardsDeck(t *testing.T, slides ...map[string]any) (data []byte, bodies []string) {
	t.Helper()
	root, ts := newXlsxTools(t)
	if _, err := run(t, ToolCreatePptx, ts, map[string]any{"relative_path": "c.pptx", "title": "卡片", "slides": slides}); err != nil {
		t.Fatal(err)
	}
	data = mustRead(t, root+"/c.pptx")
	parts, _ := packageIssues(data)
	for n := 2; n <= len(slides)+1; n++ {
		bodies = append(bodies, parts[fmt.Sprintf("ppt/slides/slide%d.xml", n)])
	}
	if issues := transitionIssues(parts); len(issues) > 0 {
		t.Errorf("the animation is malformed: %q", issues)
	}
	return data, bodies
}

func shortPage(title string, extra ...string) map[string]any {
	return map[string]any{"layout": "bullets", "title": title, "reveal": "by_click", "bullets": append([]string{"第一步灰度", "第二步放量", "第三步全量"}, extra...)}
}

// A sparse page that reveals by click shows one card per click with its marker, and the sub points of a point come
// with their card. The two card styles are animated alike: the plain bar needs no build entry, the number does.
func TestSparseRevealPageShowsOneCardPerClick(t *testing.T) {
	_, bodies := cardsDeck(t, shortPage("第一页逐条出现"), shortPage("第二页逐条出现"))
	for i, c := range []struct {
		marker string
		builds int
	}{{"Deco point bar", 3}, {"Number ", 6}} {
		body := bodies[i]
		if !strings.Contains(body, c.marker) {
			t.Errorf("page %d has no %q", i+1, c.marker)
		}
		if got := strings.Count(body, `nodeType="clickEffect"`); got != 3 {
			t.Errorf("page %d: %d click effects, want one per card", i+1, got)
		}
		if got := strings.Count(body, `nodeType="withEffect"`); got != 3 {
			t.Errorf("page %d: %d with-effects, want one marker per card", i+1, got)
		}
		if got := strings.Count(body, `<p:bldP `); got != c.builds || strings.Count(body, `animBg="1"`) != c.builds || strings.Contains(body, "<p:txEl>") {
			t.Errorf("page %d: %d build entries, want %d, each for a whole shape", i+1, got, c.builds)
		}
		// click k targets card k
		ids := regexp.MustCompile(`<p:spTgt spid="(\d+)"/>`).FindAllStringSubmatch(body, -1)
		if len(ids) != 6 {
			t.Fatalf("page %d targets: %v", i+1, ids)
		}
		for k := 1; k <= 3; k++ {
			card := regexp.MustCompile(`<p:cNvPr id="(\d+)" name="Point ` + fmt.Sprint(k) + `"`).FindStringSubmatch(body)
			if card == nil || ids[2*(k-1)][1] != card[1] {
				t.Errorf("page %d: click %d targets %v, its card is %v", i+1, k, ids[2*(k-1)], card)
			}
		}
	}
}

// A point's sub points are on its card, so a revealed card page can have them.
func TestSparseRevealPageAcceptsSubPoints(t *testing.T) {
	page := map[string]any{"layout": "bullets", "title": "带子点的逐条页", "reveal": "by_click", "bullets": []string{"第一步灰度", "- 只看命中率", "第二步放量"}}
	_, bodies := cardsDeck(t, page)
	if got := strings.Count(bodies[0], `nodeType="clickEffect"`); got != 2 {
		t.Errorf("%d clicks for two points, one with a sub point", got)
	}
}

// Sparse pages in a row alternate between the bar and the number, so they are not one construction repeated.
func TestSparsePagesInARowAlternateTheirCardStyle(t *testing.T) {
	data, bodies := cardsDeck(t, shortPage("第一页"), shortPage("第二页"), shortPage("第三页"))
	for i, wantNumber := range []bool{false, true, false} {
		if got := strings.Contains(bodies[i], `name="Number 1"`); got != wantNumber {
			t.Errorf("page %d numbered = %v, want %v", i+1, got, wantNumber)
		}
	}
	if got := findingsOf(t, data, hierarchyProblems); len(got) > 0 {
		t.Errorf("three sparse pages in a row: %q", got)
	}
}

func TestRevealShapesTimingUsesEveryIdOnce(t *testing.T) {
	x := revealShapesTimingXML([]revealStep{{{id: 4, text: true}, {id: 5}, {id: 6, text: true}}, {{id: 7, text: true}}})
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`<p:cTn id="(\d+)"`).FindAllStringSubmatch(x, -1) {
		if seen[m[1]] {
			t.Errorf("node id %s used twice", m[1])
		}
		seen[m[1]] = true
	}
	if strings.Count(x, "clickEffect") != 2 || strings.Count(x, "withEffect") != 2 || strings.Count(x, `<p:bldP spid="4" grpId="0" animBg="1"/>`) != 1 || strings.Count(x, `<p:bldP spid="6" grpId="0" animBg="1"/>`) != 1 {
		t.Errorf("%s", x)
	}
	if strings.Contains(x, `spid="5" grpId`) || strings.Contains(x, `<p:bldP spid="5"`) {
		t.Errorf("a plain shape has no text to build: %s", x)
	}
}
