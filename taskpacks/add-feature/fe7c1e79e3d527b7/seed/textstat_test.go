package textstat

import (
	"reflect"
	"testing"
)

func TestWordFreqIgnoresCaseAndPunctuation(t *testing.T) {
	got := WordFreq("Hello, hello! World. (hello)")
	want := map[string]int{"hello": 3, "world": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WordFreq = %v, want %v", got, want)
	}
}

func TestWordFreqKeepsApostrophes(t *testing.T) {
	got := WordFreq("Don't stop. don't!")
	want := map[string]int{"don't": 2, "stop": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WordFreq = %v, want %v", got, want)
	}
}

func TestTopNOrdersByCountThenAlphabetically(t *testing.T) {
	freq := map[string]int{"b": 2, "a": 2, "c": 5, "d": 1}
	got := TopN(freq, 3)
	want := []WordCount{{"c", 5}, {"a", 2}, {"b", 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TopN = %v, want %v", got, want)
	}
}

func TestTopNWithFewerWordsThanN(t *testing.T) {
	got := TopN(map[string]int{"x": 1}, 5)
	want := []WordCount{{"x", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TopN = %v, want %v", got, want)
	}
}
