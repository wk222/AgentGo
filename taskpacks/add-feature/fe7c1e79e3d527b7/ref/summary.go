package textstat

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Summary describes a piece of text.
type Summary struct {
	Total   int     // number of words, counting repeats
	Unique  int     // number of distinct words
	Longest string  // the longest word by runes; the alphabetically first if several tie
	AvgLen  float64 // average word length in runes over all words; 0 when there are none
}

// Summarize describes text, using the same idea of a word as WordFreq.
func Summarize(text string) Summary {
	words := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	var s Summary
	seen := map[string]bool{}
	runes := 0
	for _, w := range words {
		w = strings.ToLower(w)
		n := utf8.RuneCountInString(w)
		s.Total++
		runes += n
		seen[w] = true
		if n > utf8.RuneCountInString(s.Longest) || (n == utf8.RuneCountInString(s.Longest) && w < s.Longest) {
			s.Longest = w
		}
	}
	s.Unique = len(seen)
	if s.Total > 0 {
		s.AvgLen = float64(runes) / float64(s.Total)
	}
	return s
}
