// Package codeindex builds a small semantic index of source files for agent use.
package codeindex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Embedder is the narrow slice of memory.Embedder the index needs.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

type Options struct {
	WorkDir      string
	StatePath    string
	Embedder     Embedder
	Model        string
	MaxFiles     int
	MaxChunks    int
	MaxFileBytes int64
	ChunkLines   int
}

type Indexer struct {
	opt Options
	mu  sync.Mutex
	st  storedIndex
}

type storedIndex struct {
	Version int                  `json:"version"`
	Model   string               `json:"model,omitempty"`
	Files   map[string]fileState `json:"files"`
	Chunks  []storedChunk        `json:"chunks"`
}

type fileState struct {
	Hash    string `json:"hash"`
	ModUnix int64  `json:"mod_unix"`
	Size    int64  `json:"size"`
}

type storedChunk struct {
	Path      string    `json:"path"`
	StartLine int       `json:"start_line"`
	EndLine   int       `json:"end_line"`
	Text      string    `json:"text"`
	Hash      string    `json:"hash"`
	Vector    []float32 `json:"vector,omitempty"`
}

type Hit struct {
	Path      string
	StartLine int
	EndLine   int
	Score     float64
	Text      string
}

type Stats struct {
	Files    int   `json:"files"`
	Chunks   int   `json:"chunks"`
	Embedded int   `json:"embedded"`
	Skipped  int   `json:"skipped"`
	Errors   int   `json:"errors"`
	Duration int64 `json:"duration_ms"`
}

func New(opt Options) *Indexer {
	if opt.MaxFiles <= 0 {
		opt.MaxFiles = 250
	}
	if opt.MaxChunks <= 0 {
		opt.MaxChunks = 1200
	}
	if opt.MaxFileBytes <= 0 {
		opt.MaxFileBytes = 512 * 1024
	}
	if opt.ChunkLines <= 0 {
		opt.ChunkLines = 100
	}
	return &Indexer{opt: opt, st: storedIndex{Version: 1}}
}

func (x *Indexer) load() {
	if x.opt.StatePath == "" {
		return
	}
	b, err := os.ReadFile(x.opt.StatePath)
	if err != nil {
		return
	}
	var st storedIndex
	if json.Unmarshal(b, &st) == nil && st.Files != nil {
		x.st = st
	}
}

func (x *Indexer) saveLocked() {
	if x.opt.StatePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(x.opt.StatePath), 0o755)
	b, err := json.Marshal(x.st)
	if err != nil {
		return
	}
	tmp := x.opt.StatePath + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, x.opt.StatePath)
	}
}

// Refresh scans the workspace incrementally. A changed file is re-chunked and
// re-embedded as a unit; unchanged files reuse their stored vectors.
func (x *Indexer) Refresh(ctx context.Context) (Stats, error) {
	started := time.Now()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.st.Files == nil {
		x.load()
	}
	if x.st.Model != x.opt.Model {
		x.st = storedIndex{Version: 1, Model: x.opt.Model, Files: map[string]fileState{}}
	}
	if x.opt.Embedder == nil {
		return Stats{}, fmt.Errorf("semantic code index has no embedding endpoint")
	}

	files, skipped, err := x.scan()
	if err != nil {
		return Stats{}, err
	}
	stats := Stats{Skipped: skipped}
	seen := map[string]bool{}
	newChunks := make([]storedChunk, 0, len(x.st.Chunks))
	oldChunks := map[string][]storedChunk{}
	for _, ch := range x.st.Chunks {
		oldChunks[ch.Path] = append(oldChunks[ch.Path], ch)
	}

	for _, f := range files {
		if ctx.Err() != nil {
			stats.Duration = time.Since(started).Milliseconds()
			return stats, ctx.Err()
		}
		if len(newChunks) >= x.opt.MaxChunks {
			stats.Skipped++
			continue
		}
		seen[f.rel] = true
		if old, ok := x.st.Files[f.rel]; ok && old.Hash == f.hash && len(oldChunks[f.rel]) > 0 {
			for _, ch := range oldChunks[f.rel] {
				if len(newChunks) < x.opt.MaxChunks {
					newChunks = append(newChunks, ch)
				}
			}
			stats.Files++
			continue
		}
		chunks, err := x.embedFile(ctx, f)
		if err != nil {
			stats.Errors++
			if oldChunks[f.rel] != nil {
				newChunks = append(newChunks, oldChunks[f.rel]...)
			}
			continue
		}
		stats.Files++
		stats.Embedded += len(chunks)
		for _, ch := range chunks {
			if len(newChunks) < x.opt.MaxChunks {
				newChunks = append(newChunks, ch)
			}
		}
		x.st.Files[f.rel] = fileState{Hash: f.hash, ModUnix: f.mod.Unix(), Size: f.size}
	}
	for path := range x.st.Files {
		if !seen[path] {
			delete(x.st.Files, path)
		}
	}
	x.st.Chunks = newChunks
	stats.Chunks = len(newChunks)
	stats.Duration = time.Since(started).Milliseconds()
	x.st.Model = x.opt.Model
	x.saveLocked()
	return stats, nil
}

func (x *Indexer) Search(ctx context.Context, query string, limit int, prefix string) ([]Hit, Stats, error) {
	if strings.TrimSpace(query) == "" {
		return nil, Stats{}, fmt.Errorf("query is required")
	}
	if x.opt.Embedder == nil {
		return nil, Stats{}, fmt.Errorf("semantic code index has no embedding endpoint")
	}
	stats, err := x.Refresh(ctx)
	if err != nil && len(x.st.Chunks) == 0 {
		return nil, stats, err
	}
	qv, err := x.opt.Embedder.Embed(ctx, query)
	if err != nil {
		return nil, stats, fmt.Errorf("embed query: %w", err)
	}
	if limit <= 0 {
		limit = 8
	}
	if limit > 20 {
		limit = 20
	}
	prefix = filepath.ToSlash(strings.Trim(strings.TrimSpace(prefix), "/"))
	x.mu.Lock()
	chunks := append([]storedChunk(nil), x.st.Chunks...)
	x.mu.Unlock()
	var hits []Hit
	for _, ch := range chunks {
		if prefix != "" && ch.Path != prefix && !strings.HasPrefix(ch.Path, prefix+"/") {
			continue
		}
		score := cosine(qv, ch.Vector)
		if score > 0 {
			hits = append(hits, Hit{Path: ch.Path, StartLine: ch.StartLine, EndLine: ch.EndLine, Score: score, Text: ch.Text})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].Path < hits[j].Path
		}
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, stats, nil
}

type sourceFile struct {
	rel  string
	full string
	hash string
	mod  time.Time
	size int64
}

func (x *Indexer) scan() ([]sourceFile, int, error) {
	root := filepath.Clean(x.opt.WorkDir)
	var out []sourceFile
	skipped := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || skipDirs[name]) {
				return filepath.SkipDir
			}
			if len(out) >= x.opt.MaxFiles {
				return filepath.SkipDir
			}
			return nil
		}
		if len(out) >= x.opt.MaxFiles {
			skipped++
			return nil
		}
		if !sourceExt[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > x.opt.MaxFileBytes {
			skipped++
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil || binaryish(b) {
			skipped++
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(b)
		out = append(out, sourceFile{rel: filepath.ToSlash(rel), full: path, hash: hex.EncodeToString(sum[:]), mod: info.ModTime(), size: info.Size()})
		return nil
	})
	return out, skipped, err
}

func (x *Indexer) embedFile(ctx context.Context, f sourceFile) ([]storedChunk, error) {
	b, err := os.ReadFile(f.full)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	var chunks []storedChunk
	step := x.opt.ChunkLines - 15
	if step < 20 {
		step = x.opt.ChunkLines
	}
	inputs := make([]string, 0, (len(lines)/step)+1)
	for start := 0; start < len(lines); start += step {
		end := min(start+x.opt.ChunkLines, len(lines))
		text := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if len([]rune(text)) < 30 {
			continue
		}
		if len(text) > 12000 {
			text = text[:12000]
		}
		sum := sha256.Sum256([]byte(text))
		chunks = append(chunks, storedChunk{Path: f.rel, StartLine: start + 1, EndLine: end, Text: text, Hash: hex.EncodeToString(sum[:])})
		inputs = append(inputs, f.rel+"\n"+text)
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("no embeddable chunks")
	}
	vectors, err := x.embedAll(ctx, inputs)
	if err != nil {
		return nil, err
	}
	for i := range chunks {
		chunks[i].Vector = vectors[i]
	}
	return chunks, nil
}

type batchEmbedder interface {
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
}

func (x *Indexer) embedAll(ctx context.Context, inputs []string) ([][]float32, error) {
	out := make([][]float32, len(inputs))
	const batchSize = 32
	for start := 0; start < len(inputs); start += batchSize {
		end := min(start+batchSize, len(inputs))
		part := inputs[start:end]
		var vecs [][]float32
		var err error
		if be, ok := x.opt.Embedder.(batchEmbedder); ok {
			vecs, err = be.EmbedBatch(ctx, part)
		} else {
			err = fmt.Errorf("batch embeddings unsupported")
		}
		if err != nil {
			vecs = make([][]float32, len(part))
			for i, text := range part {
				vec, oneErr := x.opt.Embedder.Embed(ctx, text)
				if oneErr != nil {
					return nil, oneErr
				}
				vecs[i] = vec
			}
		}
		if len(vecs) != len(part) {
			return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(vecs), len(part))
		}
		copy(out[start:end], vecs)
	}
	return out, nil
}

func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na) / math.Sqrt(nb)
}

func binaryish(b []byte) bool {
	if len(b) > 8000 {
		b = b[:8000]
	}
	return strings.Contains(string(b), "\x00")
}

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	"bin": true, "obj": true, "out": true, "coverage": true, "__pycache__": true,
}

var sourceExt = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".py": true,
	".rs": true, ".java": true, ".kt": true, ".kts": true, ".c": true, ".cc": true,
	".cpp": true, ".h": true, ".hpp": true, ".cs": true, ".php": true, ".rb": true,
	".swift": true, ".scala": true, ".sh": true, ".ps1": true, ".sql": true,
}
