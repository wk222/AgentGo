package textstat

import (
	"fmt"
	"reflect"
	"testing"
)

func TestHiddenEmptyText(t *testing.T) {
	for _, text := range []string{"", "  ,,, ", "...!?"} {
		if got := WordFreq(text); len(got) != 0 {
			t.Errorf("WordFreq(%q) = %v, want no words", text, got)
		}
	}
}

func TestHiddenDigitsAndUnicode(t *testing.T) {
	got := WordFreq("R2D2 r2d2 Naïve NAÏVE")
	want := map[string]int{"r2d2": 2, "naïve": 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WordFreq = %v, want %v", got, want)
	}
}

func TestHiddenTopNNotPositive(t *testing.T) {
	freq := map[string]int{"a": 1, "b": 2}
	for _, n := range []int{0, -1, -3} {
		if got := TopN(freq, n); len(got) != 0 {
			t.Errorf("TopN(freq, %d) = %v, want empty", n, got)
		}
	}
	if got := TopN(nil, 3); len(got) != 0 {
		t.Errorf("TopN(nil, 3) = %v, want empty", got)
	}
}

func TestHiddenTopNIsDeterministic(t *testing.T) {
	freq := map[string]int{}
	var want []WordCount
	for i := 0; i < 40; i++ {
		w := fmt.Sprintf("w%02d", i)
		freq[w] = 1
		want = append(want, WordCount{w, 1})
	}
	for run := 0; run < 30; run++ {
		if got := TopN(freq, 40); !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d: ties are not in alphabetical order: %v", run, got[:5])
		}
	}
}

func TestHiddenEndToEnd(t *testing.T) {
	text := "the quick brown fox jumps over the lazy dog. The dog barks; the fox runs."
	got := TopN(WordFreq(text), 3)
	want := []WordCount{{"the", 4}, {"dog", 2}, {"fox", 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TopN = %v, want %v", got, want)
	}
}
