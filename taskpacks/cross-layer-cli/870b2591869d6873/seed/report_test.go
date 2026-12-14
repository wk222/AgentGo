package main

import "testing"

func entries() []Entry {
	var out []Entry
	for _, row := range [][2]string{{"INFO", "api"}, {"INFO", "api"}, {"ERROR", "db"}, {"WARN", "api"}, {"ERROR", "auth"}, {"INFO", "db"}} {
		out = append(out, Entry{Level: row[0], Service: row[1]})
	}
	return out
}

func TestSummarizeOrdersServicesByCountThenName(t *testing.T) {
	rep := Summarize(entries(), 0, 10)
	want := []ServiceCount{{"api", 3}, {"db", 2}, {"auth", 1}}
	if len(rep.Top) != len(want) {
		t.Fatalf("got %+v", rep.Top)
	}
	for i := range want {
		if rep.Top[i] != want[i] {
			t.Fatalf("got %+v, want %+v", rep.Top, want)
		}
	}
}

func TestSummarizeKeepsOnlyTheTop(t *testing.T) {
	if got := len(Summarize(entries(), 0, 2).Top); got != 2 {
		t.Fatalf("top 2 listed %d services", got)
	}
}

func TestRenderText(t *testing.T) {
	got := RenderText(Summarize(entries(), 1, 2))
	want := "entries: 6 (malformed: 1)\nlevels: INFO=3 WARN=1 ERROR=2\ntop services:\n  api 3\n  db 2\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
