package browsercontrol

import (
	"strings"
	"testing"
)

func TestJudgeEffect(t *testing.T) {
	before := &pageState{target: "T1", url: "https://a.test/list", digest: digestOf("list page")}
	for _, tc := range []struct {
		name string
		out  Outcome
		want string
	}{
		{"another tab in front", Outcome{target: "T2", URL: "https://a.test/list", digest: before.digest}, EffectOpenedTab},
		{"navigated", Outcome{target: "T1", URL: "https://a.test/detail", digest: digestOf("detail page")}, EffectNavigated},
		{"same address, new content", Outcome{target: "T1", URL: "https://a.test/list", digest: digestOf("list page, 2 selected")}, EffectPageChanged},
		{"identical page", Outcome{target: "T1", URL: "https://a.test/list", digest: before.digest}, EffectNoVisibleDiff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.out
			o.judge(before)
			if o.Effect != tc.want {
				t.Fatalf("effect = %q, want %q", o.Effect, tc.want)
			}
			warned := strings.Contains(strings.Join(o.Notes, "|"), "browser_snapshot")
			if warned != (tc.want == EffectNoVisibleDiff) {
				t.Fatalf("no-change warning present=%v for %s", warned, tc.want)
			}
		})
	}
}

func TestJudgeWithoutBeforeStaysSilent(t *testing.T) {
	o := Outcome{target: "T1", URL: "https://a.test/"}
	o.judge(nil)
	if o.Effect != "" || len(o.Notes) != 0 {
		t.Fatalf("an unreadable page before the action must not produce a verdict: %+v", o)
	}
}

func TestDigestSeesScrollAndValues(t *testing.T) {
	a := snapshot{Title: "t", URL: "u", ScrollY: 0, ScrollHeight: 3000, ViewHeight: 800}
	b := a
	b.ScrollY = 640
	if digestOf(a.render()) == digestOf(b.render()) {
		t.Fatal("a scroll must change the digest")
	}
	c := a
	c.Elements = []snapElement{{Ref: 1, Role: "textbox", Name: "q", Value: "abc", InView: true}}
	d := c
	d.Elements = []snapElement{{Ref: 1, Role: "textbox", Name: "q", Value: "abcd", InView: true}}
	if digestOf(c.render()) == digestOf(d.render()) {
		t.Fatal("typing into a field must change the digest")
	}
}
