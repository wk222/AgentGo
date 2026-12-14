package main

import (
	"strings"
	"testing"
)

func TestParseLine(t *testing.T) {
	e, ok := ParseLine("2026-03-01T10:00:00Z INFO api request ok")
	if !ok || e.Level != "INFO" || e.Service != "api" || e.Message != "request ok" {
		t.Fatalf("got %+v ok=%v", e, ok)
	}
	for _, bad := range []string{"", "INFO api", "yesterday INFO api x", "2026-03-01T10:00:00Z TRACE api x"} {
		if _, ok := ParseLine(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestParseLogCountsMalformedLines(t *testing.T) {
	in := "2026-03-01T10:00:00Z INFO api a\nnot a log line\n\n2026-03-01T10:00:01Z ERROR db b\n"
	entries, malformed := ParseLog(strings.NewReader(in))
	if len(entries) != 2 || malformed != 1 {
		t.Fatalf("entries=%d malformed=%d", len(entries), malformed)
	}
}
