package sessions

import (
	"context"
	"strings"
	"unicode"
)

// SearchHit is one conversation that mentions the words searched for: how many of its messages do, and the
// newest of them with a short stretch of text around the match.
type SearchHit struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	MessageID string `json:"message_id"`
	Role      string `json:"role"`
	Snippet   string `json:"snippet"`
	Matches   int    `json:"matches"`
	CreatedAt int64  `json:"created_at"`
}

const (
	searchAllDefault = 30
	searchAllMax     = 100
	snippetBefore    = 24
	snippetAfter     = 56
)

// SearchAll looks for query in what people and the assistant said, across every conversation, newest
// conversation first. It reads the same text SearchHistory does (the transcript shown on screen, not tool
// output or the model's own context), but is not limited to one session. The match ignores letter case for
// ASCII only, because SQLite's lower() does; Chinese needs no folding.
func (s *Store) SearchAll(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = searchAllDefault
	}
	limit = min(limit, searchAllMax)

	const where = `m.role IN ('user','assistant') AND COALESCE(m.msg_type,'text') IN ('','text')
		AND instr(lower(COALESCE(m.content,'')), lower(?)) > 0`
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.session_id, COUNT(*), MAX(m.rowid) FROM chat_messages m WHERE `+where+`
		GROUP BY m.session_id ORDER BY MAX(m.rowid) DESC LIMIT ?`, query, limit)
	if err != nil {
		return nil, err
	}
	type found struct {
		sid   string
		count int
		last  int64
	}
	var all []found
	for rows.Next() {
		var f found
		if err := rows.Scan(&f.sid, &f.count, &f.last); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close() // before the next queries: the store may hold a single connection

	out := make([]SearchHit, 0, len(all))
	for _, f := range all {
		h := SearchHit{SessionID: f.sid, Matches: f.count}
		var content string
		err := s.db.QueryRowContext(ctx, `
			SELECT m.id, m.role, COALESCE(m.content,''), COALESCE(m.created_at,0), COALESCE(s.title,'')
			FROM chat_messages m LEFT JOIN chat_sessions s ON s.id = m.session_id WHERE m.rowid = ?`, f.last,
		).Scan(&h.MessageID, &h.Role, &content, &h.CreatedAt, &h.Title)
		if err != nil {
			return nil, err
		}
		h.Snippet = snippetAround(content, query)
		out = append(out, h)
	}
	return out, nil
}

// snippetAround is the text around the first occurrence of query, on one line, with … where it was cut. When the
// words cannot be found again (it should not happen: the database matched them) the start of the text is used.
func snippetAround(content, query string) string {
	text := []rune(content)
	q := []rune(query)
	at := indexFold(text, q)
	from, to := 0, min(len(text), snippetBefore+snippetAfter)
	if at >= 0 {
		from = max(0, at-snippetBefore)
		to = min(len(text), at+len(q)+snippetAfter)
	}
	s := strings.Join(strings.Fields(string(text[from:to])), " ")
	if from > 0 {
		s = "…" + s
	}
	if to < len(text) {
		s += "…"
	}
	return s
}

// indexFold is the rune index of the first place q occurs in text, ignoring case; -1 when it does not.
func indexFold(text, q []rune) int {
	if len(q) == 0 || len(q) > len(text) {
		return -1
	}
	first := unicode.ToLower(q[0])
	for i := 0; i+len(q) <= len(text); i++ {
		if unicode.ToLower(text[i]) != first {
			continue
		}
		if strings.EqualFold(string(text[i:i+len(q)]), string(q)) {
			return i
		}
	}
	return -1
}
