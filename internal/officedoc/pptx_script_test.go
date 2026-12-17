package officedoc

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestParagraphLanguageFollowsItsScript(t *testing.T) {
	for text, want := range map[string]string{
		"缓存命中率 cache hit ratio":        "zh-CN",
		"English only":                 "zh-CN",
		"キャッシュのヒット率は六割":                "ja-JP",
		"中文里夹一个 カタカナ":                  "ja-JP",
		"캐시 적중률이 낮습니다":                 "ko-KR",
		"معدل إصابة ذاكرة التخزين 62%": "ar-SA",
		"שיעור פגיעות המטמון 62%":      "he-IL",
		"62% معدل":                     "ar-SA", // digits and signs are neutral: the first letter decides
		"Latin first then עברית":       "zh-CN",
	} {
		if got := paraLang(text); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
	for text, want := range map[string]bool{"معدل 62%": true, "שיעור": true, "62% שיעור": true, "Latin عربي": false, "中文": false, "": false, "123": false} {
		if got := isRTL(text); got != want {
			t.Errorf("isRTL(%q) = %v", text, got)
		}
	}
}

func TestSplitEmojiKeepsSequencesWhole(t *testing.T) {
	got := splitEmoji("上线🚀成功 1️⃣第一步 👨‍👩‍👧‍👦 🇨🇳 ❤️ 12")
	var texts []string
	for _, r := range got {
		if r.emoji {
			texts = append(texts, r.text)
		}
	}
	want := []string{"🚀", "1️⃣", "👨‍👩‍👧‍👦", "🇨🇳", "❤️"}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Errorf("emoji runs %q, want %q", texts, want)
	}
	var all strings.Builder
	for _, r := range got {
		all.WriteString(r.text)
	}
	if all.String() != "上线🚀成功 1️⃣第一步 👨‍👩‍👧‍👦 🇨🇳 ❤️ 12" {
		t.Errorf("the runs do not add up to the text: %q", all.String())
	}
	if n := len(splitEmoji("纯文字 plain 12")); n != 1 {
		t.Errorf("text with no emoji is one run, got %d", n)
	}
}

func TestParaXMLWritesDirectionLanguageAndEmojiFont(t *testing.T) {
	d := &deck{font: defaultFont, pal: palettes["blue"]}
	check := func(p para) string {
		x := d.paraXML(p, "FF8F1F")
		if err := xml.Unmarshal([]byte(`<r xmlns:a="a">`+x+`</r>`), new(struct{})); err != nil {
			t.Fatalf("not well-formed: %v\n%s", err, x)
		}
		return x
	}
	ar := check(para{text: "معدل الإصابة 62%", size: 20, bullet: true})
	for _, want := range []string{`rtl="1"`, `algn="r"`, `lang="ar-SA"`} {
		if !strings.Contains(ar, want) {
			t.Errorf("an Arabic paragraph lacks %s: %s", want, ar)
		}
	}
	if centred := check(para{text: "שלום", size: 20, align: "ctr"}); !strings.Contains(centred, `algn="ctr"`) || !strings.Contains(centred, `rtl="1"`) {
		t.Errorf("a centred right-to-left paragraph stays centred: %s", centred)
	}
	zh := check(para{text: "缓存 cache", size: 20})
	if strings.Contains(zh, `rtl=`) || !strings.Contains(zh, `lang="zh-CN"`) || strings.Contains(zh, emojiFont) {
		t.Errorf("a Chinese paragraph is left to right and has no emoji font: %s", zh)
	}
	if ja := check(para{text: "キャッシュ", size: 20}); !strings.Contains(ja, `lang="ja-JP"`) {
		t.Errorf("Japanese: %s", ja)
	}
	em := check(para{text: "上线🚀成功", size: 20})
	if strings.Count(em, emojiFont) != 4 || strings.Count(em, "<a:r>") != 3 { // latin, ea, cs, sym of the one emoji run
		t.Errorf("the emoji alone is set in %s: %s", emojiFont, em)
	}
}

func TestCharWidthsForOtherScripts(t *testing.T) {
	if charEm('ｶ') >= charEm('カ') || charEm('ｶ') < 0.4 {
		t.Errorf("a half-width kana is about half a full-width one: %v vs %v", charEm('ｶ'), charEm('カ'))
	}
	if charEm('é') > 0.7 || charEm('Ü') > 0.8 || charEm('ж') > 0.7 || charEm('ב') > 0.7 {
		t.Errorf("accented Latin, Cyrillic and Hebrew letters are not CJK wide: %v %v %v %v", charEm('é'), charEm('Ü'), charEm('ж'), charEm('ב'))
	}
	for _, r := range []rune{0x200D, 0xFE0F, 0x20E3, 0x0301} {
		if charEm(r) != 0 {
			t.Errorf("U+%04X joins or combines and takes no room, got %v", r, charEm(r))
		}
	}
	family := lineCount("👨‍👩‍👧‍👦", 100)
	if family != 1 || charEm('👨')*4 > 5 {
		t.Errorf("a family sequence is four emoji wide, not more: %v", charEm('👨')*4)
	}
	// German with umlauts is not measured like Chinese: this line fits on one line of 40 em.
	if n := countLines("Überprüfung der Qualitätssicherung", 40); n != 1 {
		t.Errorf("a short German line took %d lines", n)
	}
}

func TestMixedScriptDeckKeepsItsTextAndFits(t *testing.T) {
	points := []string{
		"中文 English 日本語のテキスト 한국어 텍스트 2026年12月",
		"معدل إصابة ذاكرة التخزين المؤقت 62% أقل من الهدف 90%",
		"שיעור פגיעות המטמון הוא 62% בלבד",
		"ＡＢＣ１２３ 与 ABC123 与 ｶﾀｶﾅ 全角半角",
		"🚀 上线成功 👨‍👩‍👧‍👦 1️⃣ 第一步 🇨🇳",
		"Überprüfung der Qualitätssicherung, Zażółć gęślą jaźń",
	}
	out, info, issues := createOne(t, map[string]any{"title": "多语言 🚀 Mixed", "slides": []map[string]any{
		{"layout": "bullets", "title": "混排", "bullets": points}}})
	if len(out.Warnings) != 0 {
		t.Errorf("warnings %q", out.Warnings)
	}
	if got := overflowIssues(issues); len(got) != 0 {
		t.Errorf("%q", got)
	}
	var got []string // inspect marks each bullet with "- "
	for _, line := range strings.Split(strings.Join(info.Text, "\n"), "\n") {
		got = append(got, strings.TrimPrefix(line, "- "))
	}
	if strings.Join(got, "\n") != strings.Join(points, "\n") {
		t.Errorf("the text changed on the way through the runs:\n got %q\nwant %q", got, points)
	}
}

func TestSVGTextLinesCarryTheirLanguageDirectionAndEmojiFont(t *testing.T) {
	d := testDeck()
	sc, err := d.convertSVG(svgHead + `<text x="100" y="100" font-size="24">معدل الإصابة 62%</text>` +
		`<text x="100" y="200" font-size="24">キャッシュ</text><text x="100" y="300" font-size="24">上线🚀成功</text></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	s := d.newSlide(layoutTitleOnly)
	for _, nd := range sc.nodes {
		s.writeText(nd, false)
	}
	x := s.shapes.String()
	if err := xml.Unmarshal([]byte(`<r xmlns:a="a" xmlns:p="p">`+x+`</r>`), new(struct{})); err != nil {
		t.Fatalf("not well-formed: %v", err)
	}
	for _, want := range []string{`rtl="1"`, `lang="ar-SA"`, `lang="ja-JP"`, `<a:sym typeface="` + emojiFont + `"/>`} {
		if !strings.Contains(x, want) {
			t.Errorf("the svg text lacks %s", want)
		}
	}
	if strings.Count(x, `rtl="1"`) != 1 {
		t.Errorf("only the Arabic line runs right to left")
	}
}
