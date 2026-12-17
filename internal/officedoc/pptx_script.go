package officedoc

import (
	"regexp"
	"strings"
	"unicode"
)

// Scripts other than Chinese and Latin: which language a paragraph is tagged with, which way it runs, and which runs
// are emoji. PowerPoint and WPS choose glyph forms, line-breaking rules and fallback fonts from these tags.

// paraLang is the language tag of a paragraph's runs: Japanese when it holds kana, Korean when it holds Hangul,
// Arabic or Hebrew when its first strong letter is of that script, otherwise Chinese (the deck's default).
func paraLang(text string) string {
	var kana, hangul bool
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			kana = true
		case unicode.Is(unicode.Hangul, r):
			hangul = true
		}
	}
	switch {
	case kana:
		return "ja-JP"
	case hangul:
		return "ko-KR"
	}
	switch firstStrong(text) {
	case scriptArabic:
		return "ar-SA"
	case scriptHebrew:
		return "he-IL"
	}
	return "zh-CN"
}

const (
	scriptNone = iota
	scriptArabic
	scriptHebrew
	scriptOther
)

// firstStrong is the script of the first letter that decides a paragraph's direction.
func firstStrong(text string) int {
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Arabic, r) || unicode.Is(unicode.Syriac, r) || unicode.Is(unicode.Thaana, r):
			return scriptArabic
		case unicode.Is(unicode.Hebrew, r):
			return scriptHebrew
		case unicode.IsLetter(r):
			return scriptOther
		}
	}
	return scriptNone
}

// isRTL reports a paragraph that runs right to left: its first letter is Arabic or Hebrew.
func isRTL(text string) bool {
	s := firstStrong(text)
	return s == scriptArabic || s == scriptHebrew
}

// emojiFont draws emoji; the text font has no glyphs for them and the viewer's fallback often shows boxes.
const emojiFont = "Segoe UI Emoji"

func isEmoji(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF, r >= 0x2300 && r <= 0x23FF:
		return true
	case r == 0x200D || r == 0xFE0F || r == 0x20E3 || r == 0x203C || r == 0x2049 || r == 0x2139 || r == 0x3030 || r == 0x303D:
		return true
	}
	return false
}

type textRun struct {
	text  string
	emoji bool
}

// splitEmoji cuts text into runs of emoji (sequences with joiners, variation selectors and keycaps) and of other text.
func splitEmoji(text string) []textRun {
	var runs []textRun
	var cur strings.Builder
	curEmoji := false
	flush := func() {
		if cur.Len() > 0 {
			runs = append(runs, textRun{cur.String(), curEmoji})
			cur.Reset()
		}
	}
	rs := []rune(text)
	for i, r := range rs {
		emoji := isEmoji(r) || keycapBase(rs, i)
		if emoji != curEmoji {
			flush()
			curEmoji = emoji
		}
		cur.WriteRune(r)
	}
	flush()
	return runs
}

// keycapBase is a digit, # or * that starts a keycap sequence such as 1️⃣.
func keycapBase(rs []rune, i int) bool {
	if !(rs[i] == '#' || rs[i] == '*' || (rs[i] >= '0' && rs[i] <= '9')) {
		return false
	}
	j := i + 1
	if j < len(rs) && rs[j] == 0xFE0F {
		j++
	}
	return j < len(rs) && rs[j] == 0x20E3
}

// The helpers below change run and paragraph properties that already exist in a deck (set_text reuses the first
// paragraph's, a template's placeholder text carries its own), so they edit the XML text instead of building it.
var (
	rPrFaceRE = regexp.MustCompile(`<a:(?:latin|ea|cs|sym)\b[^>]*/>`)
	rPrTailRE = regexp.MustCompile(`<a:(?:hlinkClick|hlinkMouseOver|rtl|extLst)\b`)
	rPrLangRE = regexp.MustCompile(`(<a:rPr\b[^>]*?\s)lang="[^"]*"`)
	pPrRtlRE  = regexp.MustCompile(`\srtl="[01]"`)
)

// emojiRPr is a run's properties with its fonts replaced by the emoji font, placed where the schema wants them.
func emojiRPr(rPr string) string {
	fonts := faceXML(emojiFont) + `<a:sym typeface="` + emojiFont + `"/>`
	if strings.HasSuffix(rPr, "/>") && !strings.Contains(rPr, "</a:rPr>") {
		return strings.TrimSuffix(rPr, "/>") + ">" + fonts + "</a:rPr>"
	}
	rPr = rPrFaceRE.ReplaceAllString(rPr, "")
	if loc := rPrTailRE.FindStringIndex(rPr); loc != nil {
		return rPr[:loc[0]] + fonts + rPr[loc[0]:]
	}
	return strings.TrimSuffix(rPr, "</a:rPr>") + fonts + "</a:rPr>"
}

// withLang is a run's properties tagged with the language lang.
func withLang(rPr, lang string) string {
	if rPrLangRE.MatchString(rPr) {
		return rPrLangRE.ReplaceAllString(rPr, `${1}lang="`+lang+`"`)
	}
	return strings.Replace(rPr, "<a:rPr", `<a:rPr lang="`+lang+`"`, 1)
}

// withDirection is a paragraph's properties with the reading direction of its text: right to left for Arabic and Hebrew,
// and the direction left alone (or taken off, if the old text had one) for everything else.
func withDirection(pPr string, rtl bool) string {
	had := pPrRtlRE.MatchString(pPr)
	if !rtl && !had {
		return pPr
	}
	pPr = pPrRtlRE.ReplaceAllString(pPr, "")
	switch {
	case !rtl:
		return pPr
	case pPr == "":
		return `<a:pPr rtl="1"/>`
	}
	return strings.Replace(pPr, "<a:pPr", `<a:pPr rtl="1"`, 1)
}
