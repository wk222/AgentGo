package bridge

import (
	"context"
	"strings"
	"time"

	"agentgo/internal/applog"
)

// searchSessionsMaxQuery bounds what is handed to the database: a pasted paragraph is not a search.
const searchSessionsMaxQuery = 200

// SearchSessions finds the conversations whose messages mention the words typed, newest first, each with a short
// stretch of text around the match. It searches what is on screen (what the person and the assistant said), so it
// finds the thing someone remembers saying, not tool output. An empty query is an empty answer, not an error: the
// page asks as the person types.
func (s *AppService) SearchSessions(query string, limit int) map[string]any {
	query = strings.TrimSpace(query)
	if r := []rune(query); len(r) > searchSessionsMaxQuery {
		query = string(r[:searchSessionsMaxQuery])
	}
	if query == "" {
		return map[string]any{"success": true, "query": "", "hits": []any{}}
	}
	if s.rt == nil || s.rt.Sessions() == nil {
		return map[string]any{"success": false, "error": "会话库尚未就绪"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hits, err := s.rt.Sessions().SearchAll(ctx, query, limit)
	if err != nil {
		applog.Session("SearchSessions err=%v", err)
		return map[string]any{"success": false, "error": "搜索失败：" + err.Error()}
	}
	return map[string]any{"success": true, "query": query, "hits": hits}
}
