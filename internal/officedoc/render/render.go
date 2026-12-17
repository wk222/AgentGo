// Package render turns a .pptx file into one PNG per slide by asking an installed presentation program (WPS or
// PowerPoint) to export them. The pages are cached by the content of the file, so asking again for an unchanged deck is
// free. The package knows nothing about decks: it gets a file, a list of slide numbers and a width.
package render

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// scriptVersion changes whenever a backend's way of exporting changes, so pages made the old way are not reused.
const scriptVersion = "1"

// ErrUnavailable is returned by a backend that cannot run on this machine (nothing installed, or the program
// refused to start). Manager then tries the next backend.
var ErrUnavailable = errors.New("render: backend unavailable")

// ErrPDFUnsupported is returned by a backend whose program cannot save a deck as PDF. Manager then tries the next backend,
// and reports it when none can.
var ErrPDFUnsupported = errors.New("此后端不支持 PDF 导出")

// Backend draws slides with one presentation program.
type Backend interface {
	// Name identifies the backend in results and in the cache key.
	Name() string
	// Available is a cheap check (no program is started) that the backend might work here.
	Available() bool
	// Render writes slide-NNN.png for each of slides (1-based) into outDir, width pixels wide.
	// It reports how many slides the deck has and which program drew them.
	Render(ctx context.Context, src, outDir string, slides []int, width int) (Output, error)
	// ExportPDF writes the whole deck as a PDF to dst, which the caller picked and which the backend may overwrite.
	// A backend whose program has no PDF export returns ErrPDFUnsupported.
	ExportPDF(ctx context.Context, src, dst string) (Output, error)
}

// Output is what a backend reports after drawing.
type Output struct {
	Slides  int    `json:"slides"`
	Program string `json:"program,omitempty"`
}

// Page is one rendered slide.
type Page struct {
	Slide int    `json:"slide"`
	PNG   string `json:"png"`
}

// Result is the pages of one render call.
type Result struct {
	Backend string        `json:"backend"`
	Program string        `json:"program,omitempty"`
	Slides  int           `json:"slides"`
	Pages   []Page        `json:"pages"`
	Cached  bool          `json:"cached"`
	Elapsed time.Duration `json:"-"`
}

// Manager picks a backend and keeps the cache. The zero value is not usable; fill Dir and Backends.
type Manager struct {
	// Dir is the cache root, called on every render so it can follow a workspace switch; empty means there is none.
	Dir func() string
	// Backends are tried in order; the first available one that can start wins.
	Backends []Backend

	mu sync.Mutex // one export at a time: presentation programs do not like to be driven in parallel
}

// Available reports whether any backend might work.
func (m *Manager) Available() bool {
	if m == nil {
		return false
	}
	for _, b := range m.Backends {
		if b.Available() {
			return true
		}
	}
	return false
}

// Render returns the PNGs of the given slides of src. The caller resolves the selection to slide numbers, because only
// it can read the slide count before anything is drawn.
func (m *Manager) Render(ctx context.Context, src string, slides []int, width int) (*Result, error) {
	if m == nil || m.Dir == nil {
		return nil, errors.New("rendering is not configured")
	}
	if m.Dir() == "" {
		return nil, errors.New("no workspace selected")
	}
	if len(slides) == 0 {
		return nil, errors.New("render: no slides selected")
	}
	if width < 320 || width > 3840 {
		return nil, fmt.Errorf("render: width %d is outside 320-3840", width)
	}
	slides = uniqueSorted(slides)
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var tried []string
	for _, b := range m.Backends {
		if !b.Available() {
			continue
		}
		res, err := m.renderWith(ctx, b, data, src, slides, width)
		if errors.Is(err, ErrUnavailable) {
			tried = append(tried, fmt.Sprintf("%s: %v", b.Name(), err))
			continue
		}
		return res, err
	}
	if len(tried) > 0 {
		return nil, fmt.Errorf("no presentation program could be started (%v)", tried)
	}
	return nil, errors.New("no presentation program found: install WPS Office or PowerPoint to render slides")
}

type manifest struct {
	Slides  int    `json:"slides"`
	Program string `json:"program,omitempty"`
	Backend string `json:"backend"`
	Width   int    `json:"width"`
}

func (m *Manager) renderWith(ctx context.Context, b Backend, data []byte, src string, slides []int, width int) (*Result, error) {
	sum := sha256.Sum256(data)
	key := fmt.Sprintf("%s-%s-v%s-w%d", hex.EncodeToString(sum[:])[:20], b.Name(), scriptVersion, width)
	dir := filepath.Join(m.Dir(), key)

	mf, haveManifest := readManifest(dir)
	if haveManifest && allPresent(dir, slides) {
		return result(dir, b, mf, slides, true, 0), nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	start := time.Now()
	out, err := b.Render(ctx, src, dir, slides, width)
	if err != nil {
		return nil, err
	}
	if !allPresent(dir, slides) {
		return nil, fmt.Errorf("%s drew %d slides but some of %v are missing", b.Name(), out.Slides, slides)
	}
	mf = manifest{Slides: out.Slides, Program: out.Program, Backend: b.Name(), Width: width}
	if err := writeManifest(dir, mf); err != nil {
		return nil, err
	}
	prune(m.Dir(), dir)
	return result(dir, b, mf, slides, false, time.Since(start)), nil
}

// PDF is the outcome of one ExportPDF call.
type PDF struct {
	Backend string        `json:"backend"`
	Program string        `json:"program,omitempty"`
	Slides  int           `json:"slides"`
	Bytes   int64         `json:"bytes"`
	Elapsed time.Duration `json:"-"`
}

// ExportPDF saves the deck src as a PDF at dst, replacing a file already there. The first backend that can do it
// wins; a backend that cannot start or has no PDF export is skipped, and the error says which. The file appears at dst
// only when it is a complete PDF: it is written beside dst and renamed.
func (m *Manager) ExportPDF(ctx context.Context, src, dst string) (*PDF, error) {
	if m == nil {
		return nil, errors.New("rendering is not configured")
	}
	if _, err := os.Stat(src); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var skipped []error
	for _, b := range m.Backends {
		if !b.Available() {
			continue
		}
		part, err := os.CreateTemp(filepath.Dir(dst), ".officedoc-*.pdf")
		if err != nil {
			return nil, err
		}
		part.Close()
		start := time.Now()
		out, err := b.ExportPDF(ctx, src, part.Name())
		if err == nil {
			err = checkPDF(part.Name())
		}
		if err != nil {
			os.Remove(part.Name())
			if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrPDFUnsupported) {
				skipped = append(skipped, fmt.Errorf("%s: %w", b.Name(), err))
				continue
			}
			return nil, err
		}
		if err := os.Rename(part.Name(), dst); err != nil {
			os.Remove(part.Name())
			return nil, err
		}
		st, err := os.Stat(dst)
		if err != nil {
			return nil, err
		}
		return &PDF{Backend: b.Name(), Program: out.Program, Slides: out.Slides, Bytes: st.Size(), Elapsed: time.Since(start)}, nil
	}
	if len(skipped) > 0 {
		return nil, errors.Join(skipped...)
	}
	return nil, errors.New("no presentation program found: install WPS Office or PowerPoint to export a PDF")
}

// checkPDF refuses a file that is empty or does not start like a PDF: a program that reports success and leaves a
// stub would otherwise hand the user a document that does not open.
func checkPDF(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 5)
	if n, _ := io.ReadFull(f, head); n < len(head) || string(head) != "%PDF-" {
		return errors.New("the presentation program reported success but did not write a PDF")
	}
	return nil
}

// maxCachedDecks bounds the cache: the oldest rendered decks go first, never the one just drawn.
const maxCachedDecks = 30

func prune(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) <= maxCachedDecks {
		return
	}
	type aged struct {
		path string
		at   time.Time
	}
	var all []aged
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && filepath.Join(root, e.Name()) != keep {
			all = append(all, aged{filepath.Join(root, e.Name()), info.ModTime()})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	for i := 0; i < len(all)-(maxCachedDecks-1); i++ {
		_ = os.RemoveAll(all[i].path)
	}
}

func result(dir string, b Backend, mf manifest, slides []int, cached bool, took time.Duration) *Result {
	r := &Result{Backend: b.Name(), Program: mf.Program, Slides: mf.Slides, Cached: cached, Elapsed: took}
	for _, n := range slides {
		r.Pages = append(r.Pages, Page{Slide: n, PNG: pagePath(dir, n)})
	}
	return r
}

func pagePath(dir string, n int) string { return filepath.Join(dir, fmt.Sprintf("slide-%03d.png", n)) }

func allPresent(dir string, slides []int) bool {
	for _, n := range slides {
		if st, err := os.Stat(pagePath(dir, n)); err != nil || st.Size() == 0 {
			return false
		}
	}
	return true
}

func readManifest(dir string) (manifest, bool) {
	var mf manifest
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil || json.Unmarshal(raw, &mf) != nil || mf.Slides == 0 {
		return manifest{}, false
	}
	return mf, true
}

// writeManifest goes through a temp file so a crash never leaves a half-written manifest that would pass for a hit.
func writeManifest(dir string, mf manifest) error {
	raw, err := json.Marshal(mf)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".manifest-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "manifest.json"))
}

func uniqueSorted(in []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, n := range in {
		if n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}
