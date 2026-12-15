package sessions

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func seedChat(t *testing.T, st *Store, title string, lines ...[2]string) string {
	t.Helper()
	ctx := context.Background()
	s, err := st.Create(ctx, title)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if _, err := st.AppendMessage(ctx, s.ID, l[0], l[1], "text", nil); err != nil {
			t.Fatal(err)
		}
	}
	return s.ID
}

func TestSearchAllFindsTheWordsAcrossConversationsNewestFirst(t *testing.T) {
	st := openTestStore(t)
	a := seedChat(t, st, "周报", [2]string{"user", "帮我写本周周报，重点是季度汇报"}, [2]string{"assistant", "好的，季度汇报部分已经写好"})
	seedChat(t, st, "无关", [2]string{"user", "今天天气怎么样"})
	c := seedChat(t, st, "会议", [2]string{"user", "整理一下季度汇报的会议纪要"})

	hits, err := st.SearchAll(context.Background(), "季度汇报", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("want 2 conversations, got %d: %+v", len(hits), hits)
	}
	if hits[0].SessionID != c || hits[1].SessionID != a {
		t.Fatalf("newest conversation must come first: %+v", hits)
	}
	if hits[0].Title != "会议" || hits[0].Matches != 1 || hits[1].Matches != 2 {
		t.Fatalf("title and counts wrong: %+v", hits)
	}
	if hits[1].Role != "assistant" || !strings.Contains(hits[1].Snippet, "季度汇报") {
		t.Fatalf("the snippet must be from the newest matching message and hold the words: %+v", hits[1])
	}
}

func TestSearchAllSkipsWhatThePersonNeverSawAndEmptyQueries(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	s, err := st.Create(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct{ role, typ string }{{"tool", "text"}, {"system", "text"}, {"assistant", "tool_call"}} {
		if _, err := st.AppendMessage(ctx, s.ID, m.role, "密钥轮换方案", m.typ, nil); err != nil {
			t.Fatal(err)
		}
	}
	if hits, err := st.SearchAll(ctx, "密钥轮换", 10); err != nil || len(hits) != 0 {
		t.Fatalf("tool output, system text and tool calls must not be searched: %+v err=%v", hits, err)
	}
	for _, q := range []string{"", "   ", "\n"} {
		if hits, err := st.SearchAll(ctx, q, 10); err != nil || hits != nil {
			t.Fatalf("empty query %q: %+v err=%v", q, hits, err)
		}
	}
}

func TestSearchAllIgnoresASCIICaseAndTreatsSymbolsAsPlainText(t *testing.T) {
	st := openTestStore(t)
	seedChat(t, st, "q3", [2]string{"user", "Q3 Revenue grew 100% over plan"})
	seedChat(t, st, "other", [2]string{"user", "Revenue grew 1000 units"})
	ctx := context.Background()
	if hits, _ := st.SearchAll(ctx, "q3 REVENUE", 10); len(hits) != 1 {
		t.Fatalf("ASCII case must not matter: %+v", hits)
	}
	// % and _ are wildcards in LIKE; here they are just characters.
	if hits, _ := st.SearchAll(ctx, "100%", 10); len(hits) != 1 || hits[0].Title != "q3" {
		t.Fatalf("a percent sign must match itself only: %+v", hits)
	}
	for _, q := range []string{"'; DROP TABLE chat_messages; --", `"`, "_"} {
		if _, err := st.SearchAll(ctx, q, 10); err != nil {
			t.Fatalf("query %q must be harmless: %v", q, err)
		}
	}
	if hits, _ := st.SearchAll(ctx, "Revenue", 10); len(hits) != 2 {
		t.Fatalf("the table must still be there: %+v", hits)
	}
}

func TestSearchAllLimitIsClamped(t *testing.T) {
	st := openTestStore(t)
	for i := 0; i < 5; i++ {
		seedChat(t, st, "c", [2]string{"user", "共同的词"})
	}
	ctx := context.Background()
	if hits, _ := st.SearchAll(ctx, "共同", 3); len(hits) != 3 {
		t.Fatalf("limit 3: got %d", len(hits))
	}
	if hits, _ := st.SearchAll(ctx, "共同", 100000); len(hits) != 5 {
		t.Fatalf("a huge limit is clamped, not an error: got %d", len(hits))
	}
	if hits, _ := st.SearchAll(ctx, "共同", -1); len(hits) != 5 {
		t.Fatalf("a negative limit means the default: got %d", len(hits))
	}
}

func TestSnippetAroundCutsOnRunesAndKeepsOneLine(t *testing.T) {
	long := strings.Repeat("前文内容。", 30) + "关键词" + strings.Repeat("后文内容。", 30)
	got := snippetAround(long, "关键词")
	if !strings.Contains(got, "关键词") || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("cut on both sides and holding the words: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("must stay valid UTF-8: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > snippetBefore+snippetAfter+len([]rune("关键词"))+2 {
		t.Fatalf("too long: %d runes", n)
	}
	multi := snippetAround("第一行\n\n第二行  有空格\t和制表", "第二行")
	if strings.ContainsAny(multi, "\n\t") || strings.Contains(multi, "  ") {
		t.Fatalf("newlines and runs of spaces become single spaces: %q", multi)
	}
	if got := snippetAround("很短", "很短"); got != "很短" {
		t.Fatalf("a short text is whole and unmarked: %q", got)
	}
	if got := snippetAround(strings.Repeat("😀", 200), "找不到"); !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("a miss falls back to the start, without splitting an emoji: %q", got)
	}
	if got := snippetAround("The QUARTER report", "quarter"); !strings.Contains(got, "QUARTER") {
		t.Fatalf("the snippet keeps the original letters: %q", got)
	}
}
