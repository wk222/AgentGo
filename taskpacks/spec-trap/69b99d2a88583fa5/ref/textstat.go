// Package textstat counts words in text.
package textstat

import (
	"sort"
	"strings"
	"unicode"
)

// WordCount is one word and how many times it occurs.
type WordCount struct {
	Word  string
	Count int
}

// WordFreq counts how often each word occurs.
//
// A word is a run of letters, digits and apostrophes; anything else separates words.
// Words are compared without regard to case, so "Hello," and "hello" are the same
// word, and "Don't" is the word "don't".
func WordFreq(text string) map[string]int {
	freq := map[string]int{}
	words := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	for _, w := range words {
		freq[strings.ToLower(w)]++
	}
	return freq
}

// TopN returns the n most frequent words, most frequent first. Words with the same
// count come in alphabetical order. If there are fewer than n distinct words, all of
// them are returned. If n is not positive the result is empty.
func TopN(freq map[string]int, n int) []WordCount {
	if n <= 0 {
		return []WordCount{}
	}
	all := make([]WordCount, 0, len(freq))
	for w, c := range freq {
		all = append(all, WordCount{w, c})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Count != all[j].Count {
			return all[i].Count > all[j].Count
		}
		return all[i].Word < all[j].Word
	})
	if n > len(all) {
		n = len(all)
	}
	return all[:n]
}
