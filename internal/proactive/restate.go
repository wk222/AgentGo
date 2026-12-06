package proactive

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// restateMinShared is the fewest phrases two texts must share before any
	// ratio means anything. A ratio on a tiny text is cheap: a two-character
	// acknowledgement is "fully contained" in every proposal that has those
	// characters in it.
	restateMinShared = 3
	// restateHead is how many phrases of each side are read. The instruction is
	// at the front of a message and pasted material comes after it, and an overlap
	// measured against the smaller side grows with the length of the larger one.
	restateHead = 60
)

// RestatementScore answers the one question a replay needs answered: did the
// person, in their own words, ask for what the candidate proposed? It returns
// 0 unless at least restateMinShared phrases are shared, and otherwise the share
// of the smaller side's phrases that the other side also has (0..1).
//
// It is stricter than TaskSimilarity on purpose, because the two are wrong at
// different costs. A proposal that slips past de-duplication is one extra line
// in a shadow ledger. A false "they asked for it themselves" is a wrong label:
// it raises Want, the number that eventually decides whether anyone is
// interrupted. The label has to be a conservative lower bound.
//
// The unit is a phrase: two adjacent Han characters, or a whole Latin word. A
// single Han character carries almost no identity, so TaskSimilarity's
// per-character overlap matches unrelated sentences by coincidence. Measured on
// one person's real history (137 asks in 124 sessions over 37 days), replaying
// synthetic unrelated candidates over the real 7-day windows at threshold 0.5,
// TaskSimilarity matched 25% of model-shaped candidates and 14% of "remember
// this" candidates; this function matches 2.5% and 1.4%. The two limits above
// come from the same measurement. Against a synthetic 400-phrase ask built from
// that person's own clauses, TaskSimilarity matched 99% of unrelated candidates
// at 0.5 and 73% even at 0.8; with the head cap this stays near 5% at any length.
//
// What it does not do: it has no notion of synonyms (so "运行 execute_bash" and
// "执行 bash" share nothing), and none of negation. The negation gap was looked
// for and not found: of 728 strongly overlapping cross-session pairs in that
// history, none had one side negating the shared content. If a replay report
// ever shows a matched ask that contradicts its candidate, add that check then,
// with the real case as the test.
func RestatementScore(task, ask string) float64 {
	return restateScore(newPhraseSet(task), newPhraseSet(ask))
}

// phraseSet is one text reduced to its phrases, in order of appearance, without
// repeats, at most restateHead of them.
type phraseSet struct {
	list []string
	set  map[string]struct{}
}

func newPhraseSet(s string) phraseSet {
	list := phrases(s)
	set := make(map[string]struct{}, len(list))
	for _, p := range list {
		set[p] = struct{}{}
	}
	return phraseSet{list: list, set: set}
}

func restateScore(t, a phraseSet) float64 {
	if len(t.list) == 0 || len(a.list) == 0 {
		return 0
	}
	shared := 0
	for _, p := range t.list {
		if _, ok := a.set[p]; ok {
			shared++
		}
	}
	if shared < restateMinShared {
		return 0
	}
	return float64(shared) / float64(min(len(t.list), len(a.list)))
}

// phrases splits text into the pieces RestatementScore compares.
//
// A run of Han characters yields its adjacent pairs. The stop characters
// (我 的 了 请 帮 把) and anything that is not Han end a run, so a pair is never
// formed across them, and a Han character left alone is dropped: one character
// is not evidence. A run of letters, digits, '_' and '-' stays whole, lower
// cased, so "execute_bash" does not dissolve; a one-letter run or a stop word
// is dropped.
func phrases(s string) []string {
	out := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	add := func(p string) {
		if len(out) >= restateHead {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	var han, latin []rune
	flushHan := func() {
		for i := 0; i+1 < len(han); i++ {
			add(string(han[i : i+2]))
		}
		han = han[:0]
	}
	flushLatin := func() {
		if len(latin) > 0 {
			w := strings.ToLower(string(latin))
			if utf8.RuneCountInString(w) >= 2 && !stopWords[w] {
				add(w)
			}
		}
		latin = latin[:0]
	}
	for _, r := range s {
		switch {
		case isHan(r):
			flushLatin()
			if stopWords[string(r)] {
				flushHan()
			} else {
				han = append(han, r)
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushHan()
			latin = append(latin, r)
		default:
			flushHan()
			flushLatin()
		}
	}
	flushHan()
	flushLatin()
	return out
}
