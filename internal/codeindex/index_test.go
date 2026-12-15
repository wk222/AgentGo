package codeindex_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agentgo/internal/codeindex"
	"agentgo/internal/memory"
)

type embeddingEndpoint struct {
	srv   *httptest.Server
	calls atomic.Int64
}

func newEmbeddingEndpoint(t *testing.T) *embeddingEndpoint {
	t.Helper()
	e := &embeddingEndpoint{}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var inputs []string
		var one string
		if json.Unmarshal(req.Input, &one) == nil {
			inputs = []string{one}
		} else if err := json.Unmarshal(req.Input, &inputs); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e.calls.Add(int64(len(inputs)))
		data := make([]map[string]any, len(inputs))
		for i, input := range inputs {
			data[i] = map[string]any{"embedding": vectorFor(input), "index": i}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func vectorFor(text string) []float64 {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "authentication"):
		return []float64{1, 0.1, 0}
	case strings.Contains(lower, "database"):
		return []float64{0, 1, 0.1}
	default:
		return []float64{0.1, 0, 1}
	}
}

func writeSource(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeSource(t, root, "auth.go", `package sample

// AuthenticationLogin validates a password and creates the user session.
func AuthenticationLogin(user, password string) error {
	return checkAuthenticationPassword(user, password)
}
`)
	writeSource(t, root, "billing.go", `package sample

// DatabaseBilling stores invoice rows in the billing database.
func DatabaseBilling() error {
	return writeInvoiceDatabaseRow()
}
`)
	return root
}

func newTestIndexer(endpoint *embeddingEndpoint, root, state, model string) *codeindex.Indexer {
	return codeindex.New(codeindex.Options{
		WorkDir:   root,
		StatePath: state,
		Embedder: memory.NewEmbedder(memory.EmbeddingConfig{
			APIBase: endpoint.srv.URL,
			APIKey:  "test-key",
			Model:   model,
		}),
		Model:      model,
		ChunkLines: 20,
	})
}

func TestSemanticIndexRanksPersistsIncrementallyAndInvalidatesModel(t *testing.T) {
	endpoint := newEmbeddingEndpoint(t)
	root := seedWorkspace(t)
	state := filepath.Join(t.TempDir(), "index.json")
	ctx := context.Background()

	idx := newTestIndexer(endpoint, root, state, "embed-v1")
	hits, stats, err := idx.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) == 0 || hits[0].Path != "auth.go" {
		t.Fatalf("top hit = %+v, want auth.go first", hits)
	}
	if stats.Embedded != 2 || stats.Chunks != 2 {
		t.Fatalf("first index stats = %+v, want 2 embedded chunks", stats)
	}
	if got := endpoint.calls.Load(); got != 3 {
		t.Fatalf("first search embedding calls = %d, want 3 (2 chunks + query)", got)
	}

	_, stats, err = idx.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("second search: %v", err)
	}
	if stats.Embedded != 0 {
		t.Fatalf("unchanged files were embedded again: %+v", stats)
	}
	if got := endpoint.calls.Load(); got != 4 {
		t.Fatalf("second search calls = %d, want 4 (only the query)", got)
	}

	writeSource(t, root, "billing.go", `package sample

// DatabaseBilling stores invoice rows in the billing database.
func DatabaseBilling() error {
	return writeInvoiceDatabaseRowV2()
}
`)
	_, stats, err = idx.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("changed search: %v", err)
	}
	if stats.Embedded != 1 {
		t.Fatalf("changed file stats = %+v, want only billing.go embedded", stats)
	}
	if got := endpoint.calls.Load(); got != 6 {
		t.Fatalf("changed search calls = %d, want 6 (changed chunk + query)", got)
	}

	reloaded := newTestIndexer(endpoint, root, state, "embed-v1")
	_, stats, err = reloaded.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("reloaded search: %v", err)
	}
	if stats.Embedded != 0 {
		t.Fatalf("persisted vectors were not reused: %+v", stats)
	}
	if got := endpoint.calls.Load(); got != 7 {
		t.Fatalf("reloaded search calls = %d, want 7 (only the query)", got)
	}

	changedModel := newTestIndexer(endpoint, root, state, "embed-v2")
	_, stats, err = changedModel.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("changed model search: %v", err)
	}
	if stats.Embedded != 2 {
		t.Fatalf("model change did not rebuild vectors: %+v", stats)
	}
	if got := endpoint.calls.Load(); got != 10 {
		t.Fatalf("model-change search calls = %d, want 10 (2 chunks + query)", got)
	}

	if err := os.Remove(filepath.Join(root, "auth.go")); err != nil {
		t.Fatal(err)
	}
	hits, stats, err = changedModel.Search(ctx, "authentication login flow", 5, "")
	if err != nil {
		t.Fatalf("post-delete search: %v", err)
	}
	for _, h := range hits {
		if h.Path == "auth.go" {
			t.Fatalf("deleted file remained in hits: %+v", hits)
		}
	}
	if stats.Chunks != 1 {
		t.Fatalf("post-delete chunks = %+v, want one remaining chunk", stats)
	}
}

func TestSemanticIndexReportsEndpointFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no embeddings", http.StatusBadGateway)
	}))
	defer srv.Close()
	root := seedWorkspace(t)
	idx := codeindex.New(codeindex.Options{
		WorkDir: root,
		Embedder: memory.NewEmbedder(memory.EmbeddingConfig{
			APIBase: srv.URL,
			APIKey:  "test-key",
			Model:   "embed-v1",
		}),
		Model:      "embed-v1",
		ChunkLines: 20,
	})
	_, _, err := idx.Search(context.Background(), "authentication", 5, "")
	if err == nil || !strings.Contains(err.Error(), "embed query") {
		t.Fatalf("endpoint failure err = %v, want embed query failure", err)
	}
}
