package codetools

import (
	"context"
	"fmt"
	"strings"

	"agentgo/internal/codeindex"
	"agentgo/internal/coderuntime"
)

type semanticArgs struct {
	Query string `json:"query"`
	Path  string `json:"path"`
	Limit int    `json:"limit"`
}

// SemanticSearchTool exposes the optional source-code embedding index to the
// agent. The tool is read-only and workspace-scoped; it is for choosing agent
// context, not for editor completion or IDE UI.
func SemanticSearchTool(idx *codeindex.Indexer) coderuntime.Tool {
	return coderuntime.Tool{
		Name: "semantic_search",
		Description: "Search the workspace's source files by meaning using the optional local semantic code index. " +
			"Use this when grep/glob are too literal and you need code related to a concept, behavior, or error flow. " +
			"It returns ranked file chunks; verify with code_view before editing.",
		Schema: objSchema(map[string]any{
			"query": prop("string", "Natural-language or code-like description of what to find"),
			"path":  prop("string", "Optional file or directory prefix inside the workspace to restrict results"),
			"limit": prop("integer", "Maximum results, 1-20 (default 8)"),
		}, "query"),
		Parallel: false,
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (coderuntime.ToolResult, error) {
			var a semanticArgs
			if r, bad := decode(argsJSON, &a); bad {
				return r, nil
			}
			if idx == nil {
				return toolErr("semantic code search is not configured."), nil
			}
			hits, stats, err := idx.Search(ctx, a.Query, a.Limit, a.Path)
			if err != nil {
				return toolErr("Semantic code search unavailable: " + err.Error()), nil
			}
			if len(hits) == 0 {
				return toolOK(fmt.Sprintf("No semantic code matches for %q. Indexed %d chunks from %d files.", a.Query, stats.Chunks, stats.Files)), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Semantic code matches for %q (index: %d chunks from %d files, refreshed in %d ms):\n\n", a.Query, stats.Chunks, stats.Files, stats.Duration)
			for i, h := range hits {
				snippet := strings.TrimSpace(h.Text)
				if len(snippet) > 1200 {
					snippet = snippet[:1200] + "\n…"
				}
				fmt.Fprintf(&b, "%d. %s:%d-%d score=%.3f\n```\n%s\n```\n\n", i+1, h.Path, h.StartLine, h.EndLine, h.Score, snippet)
			}
			return withSummary(toolOK(strings.TrimSpace(b.String())), fmt.Sprintf("%d semantic matches", len(hits))), nil
		},
	}
}
