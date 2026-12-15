package bridge

import (
	"strings"
	"testing"

	"agentgo/internal/sessions"
)

func TestSearchSessionsAnswersWithTheHitsAndTheCleanedQuery(t *testing.T) {
	svc, store, _ := sessionService(t)
	ctx := t.Context()
	a, _ := store.Create(ctx, "周报")
	_, _ = store.AppendMessage(ctx, a.ID, "user", "帮我写本周周报，重点是季度汇报", "text", nil)
	b, _ := store.Create(ctx, "闲聊")
	_, _ = store.AppendMessage(ctx, b.ID, "user", "今天天气怎么样", "text", nil)

	got := svc.SearchSessions("  季度汇报 ", 10)
	if got["success"] != true || got["query"] != "季度汇报" {
		t.Fatalf("answer: %v", got)
	}
	hits, ok := got["hits"].([]sessions.SearchHit)
	if !ok || len(hits) != 1 || hits[0].SessionID != a.ID || hits[0].Title != "周报" || !strings.Contains(hits[0].Snippet, "季度汇报") {
		t.Fatalf("hits: %#v", got["hits"])
	}
}

func TestSearchSessionsTreatsAnEmptyQueryAsNothingFoundNotAFailure(t *testing.T) {
	svc, _, _ := sessionService(t)
	for _, q := range []string{"", "   "} {
		got := svc.SearchSessions(q, 10)
		hits, ok := got["hits"].([]any)
		if got["success"] != true || !ok || len(hits) != 0 {
			t.Fatalf("query %q: %v", q, got)
		}
	}
}

func TestSearchSessionsCapsAPastedParagraph(t *testing.T) {
	svc, _, _ := sessionService(t)
	got := svc.SearchSessions(strings.Repeat("字", 5000), 10)
	if got["success"] != true {
		t.Fatalf("answer: %v", got)
	}
	if q, _ := got["query"].(string); len([]rune(q)) != searchSessionsMaxQuery {
		t.Fatalf("query kept %d characters, want %d", len([]rune(q)), searchSessionsMaxQuery)
	}
}
