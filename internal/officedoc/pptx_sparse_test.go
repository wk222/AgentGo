package officedoc

import (
	"reflect"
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

// A page that reveals one point per click animates one text box, so it keeps it however short it is; a page with a
// single point, or points that already take the body, stays a text box too.
func TestSparsePagesThatCannotBeCardsStayPlain(t *testing.T) {
	for name, in := range map[string]map[string]any{
		"reveal":     {"layout": "bullets", "title": "逐条出现的要点", "reveal": "by_click", "bullets": []string{"甲", "乙", "丙"}},
		"one point":  {"layout": "bullets", "title": "只有一条的要点", "bullets": []string{"甲"}},
		"five short": {"layout": "bullets", "title": "五条很短的要点", "bullets": []string{"甲", "乙", "丙", "丁", "戊"}},
	} {
		s := lastSlide(t, qualityDeck(t, in))
		if len(shapesNamed(s, "Point ")) != 0 || len(shapesNamed(s, "Content")) != 1 {
			t.Errorf("%s: %+v", name, s.shapes)
		}
	}
	data := qualityDeck(t, map[string]any{"layout": "bullets", "title": "逐条出现的要点", "reveal": "by_click", "bullets": []string{"甲", "乙", "丙"}})
	animated := false
	mutate(t, data, func(name, body string) string {
		if isSlide(name) && strings.Contains(body, "逐条出现") {
			animated = strings.Contains(body, "<p:timing")
		}
		return body
	})
	if !animated {
		t.Error("the click-by-click page lost its animation")
	}
}
