package codetools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/codeindex"
)

type semanticTestEmbedder struct{}

func (semanticTestEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "authentication") {
		return []float32{1, 0.1, 0}, nil
	}
	if strings.Contains(lower, "database") {
		return []float32{0, 1, 0.1}, nil
	}
	return []float32{0.1, 0, 1}, nil
}

func TestSemanticSearchToolReturnsRankedWorkspaceChunks(t *testing.T) {
	root := t.TempDir()
	writeLines(t, filepath.Join(root, "auth.go"), "package sample", "// authentication login validates the password", "func AuthenticationLogin() {}")
	writeLines(t, filepath.Join(root, "billing.go"), "package sample", "// database billing writes invoice rows", "func DatabaseBilling() {}")
	idx := codeindex.New(codeindex.Options{
		WorkDir:    root,
		Embedder:   semanticTestEmbedder{},
		Model:      "test",
		ChunkLines: 20,
	})
	tool := SemanticSearchTool(idx)
	if ToolName(tool.Name) != "code_semantic_search" {
		t.Fatalf("adapted name = %q", ToolName(tool.Name))
	}

	res, err := tool.Run(context.Background(), "", "", `{"query":"authentication login flow","limit":1}`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", res.Content)
	}
	if !strings.Contains(res.Content, "auth.go:1-") || strings.Contains(res.Content, "billing.go:1-") {
		t.Fatalf("ranked output missing auth.go or over the limit:\n%s", res.Content)
	}
	if res.Summary != "1 semantic matches" {
		t.Fatalf("summary = %q", res.Summary)
	}
}

func TestSemanticSearchToolRejectsBadJSON(t *testing.T) {
	tool := SemanticSearchTool(nil)
	res, err := tool.Run(context.Background(), "", "", `{bad`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.IsError || res.Summary != "" {
		t.Fatalf("bad JSON result = error:%v summary:%q", res.IsError, res.Summary)
	}
}
