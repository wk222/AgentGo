package textstat

import "testing"

func TestHiddenSummarize(t *testing.T) {
	cases := []struct {
		name string
		text string
		want Summary
	}{
		{"empty", "", Summary{}},
		{"only punctuation", " ,.! ", Summary{}},
		{"tie goes to the alphabetically first", "The quick brown fox", Summary{Total: 4, Unique: 4, Longest: "brown", AvgLen: 4.0}},
		{"repeats and case", "go Go GO gopher", Summary{Total: 4, Unique: 2, Longest: "gopher", AvgLen: 3.0}},
		{"length is in runes", "Naïve café", Summary{Total: 2, Unique: 2, Longest: "naïve", AvgLen: 4.5}},
		{"apostrophes are part of words", "don't stop", Summary{Total: 2, Unique: 2, Longest: "don't", AvgLen: 4.5}},
		{"digits are part of words", "R2D2 and c3po", Summary{Total: 3, Unique: 3, Longest: "c3po", AvgLen: 11.0 / 3.0}},
	}
	for _, c := range cases {
		if got := Summarize(c.text); got != c.want {
			t.Errorf("%s: Summarize(%q) = %+v, want %+v", c.name, c.text, got, c.want)
		}
	}
}
