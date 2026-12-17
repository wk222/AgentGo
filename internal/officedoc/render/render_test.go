package render

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fakeBackend draws one-byte "pages" and counts how often it was asked to.
type fakeBackend struct {
	name  string
	off   bool
	err   error
	calls int
	total int

	// pdf is what ExportPDF writes; pdfErr, when set, is what it fails with.
	pdf      string
	pdfErr   error
	pdfCalls int
}

func (f *fakeBackend) Name() string    { return f.name }
func (f *fakeBackend) Available() bool { return !f.off }
func (f *fakeBackend) Render(_ context.Context, _, outDir string, slides []int, _ int) (Output, error) {
	f.calls++
	if f.err != nil {
		return Output{}, f.err
	}
	for _, n := range slides {
		if err := os.WriteFile(pagePath(outDir, n), []byte{1}, 0o644); err != nil {
			return Output{}, err
		}
	}
	return Output{Slides: f.total, Program: "fake 1"}, nil
}

func (f *fakeBackend) ExportPDF(_ context.Context, _, dst string) (Output, error) {
	f.pdfCalls++
	if f.pdfErr != nil {
		return Output{}, f.pdfErr
	}
	if err := os.WriteFile(dst, []byte(f.pdf), 0o644); err != nil {
		return Output{}, err
	}
	return Output{Slides: f.total, Program: "fake 1"}, nil
}

func newDeck(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "d.pptx")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func manager(t *testing.T, bs ...Backend) *Manager {
	cache := t.TempDir()
	return &Manager{Dir: func() string { return cache }, Backends: bs}
}

func TestSecondRenderOfAnUnchangedDeckIsServedFromTheCache(t *testing.T) {
	f := &fakeBackend{name: "fake", total: 5}
	m := manager(t, f)
	src := newDeck(t, "one")

	first, err := m.Render(context.Background(), src, []int{3, 1}, 1280)
	if err != nil || first.Cached || f.calls != 1 {
		t.Fatalf("first: %+v err=%v calls=%d", first, err, f.calls)
	}
	if len(first.Pages) != 2 || first.Pages[0].Slide != 1 || first.Pages[1].Slide != 3 || first.Slides != 5 {
		t.Fatalf("pages must come back sorted with the deck's slide count: %+v", first)
	}
	second, err := m.Render(context.Background(), src, []int{1, 3}, 1280)
	if err != nil || !second.Cached || f.calls != 1 {
		t.Fatalf("second: %+v err=%v calls=%d", second, err, f.calls)
	}
}

func TestAChangedDeckOrWidthIsRenderedAgain(t *testing.T) {
	f := &fakeBackend{name: "fake", total: 2}
	m := manager(t, f)
	src := newDeck(t, "one")
	if _, err := m.Render(context.Background(), src, []int{1}, 1280); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Render(context.Background(), src, []int{1}, 800); err != nil || f.calls != 2 {
		t.Fatalf("another width must not reuse pages: calls=%d err=%v", f.calls, err)
	}
	if err := os.WriteFile(src, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Render(context.Background(), src, []int{1}, 1280); err != nil || f.calls != 3 {
		t.Fatalf("an edited deck must not reuse pages: calls=%d err=%v", f.calls, err)
	}
}

func TestAMissingPageIsDrawnAgain(t *testing.T) {
	f := &fakeBackend{name: "fake", total: 4}
	m := manager(t, f)
	src := newDeck(t, "one")
	r, err := m.Render(context.Background(), src, []int{1, 2}, 1280)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.Pages[1].PNG); err != nil {
		t.Fatal(err)
	}
	if again, err := m.Render(context.Background(), src, []int{1, 2}, 1280); err != nil || again.Cached || f.calls != 2 {
		t.Fatalf("a deleted page must be drawn again: %+v err=%v calls=%d", again, err, f.calls)
	}
}

func TestFallsThroughToTheNextBackendOnlyWhenTheFirstIsUnavailable(t *testing.T) {
	cantStart := &fakeBackend{name: "a", err: fmt.Errorf("%w: no COM", ErrUnavailable)}
	works := &fakeBackend{name: "b", total: 1}
	m := manager(t, &fakeBackend{name: "off", off: true}, cantStart, works)
	r, err := m.Render(context.Background(), newDeck(t, "x"), []int{1}, 1280)
	if err != nil || r.Backend != "b" || cantStart.calls != 1 {
		t.Fatalf("%+v err=%v", r, err)
	}

	broken := &fakeBackend{name: "a", err: errors.New("the file is corrupt")}
	never := &fakeBackend{name: "b", total: 1}
	m = manager(t, broken, never)
	if _, err := m.Render(context.Background(), newDeck(t, "x"), []int{1}, 1280); err == nil || never.calls != 0 {
		t.Fatalf("a real failure must be reported, not hidden by the next backend: err=%v calls=%d", err, never.calls)
	}
}

func TestNoBackendIsSaidPlainly(t *testing.T) {
	m := manager(t, &fakeBackend{name: "off", off: true})
	if m.Available() {
		t.Fatal("Available must be false")
	}
	if _, err := m.Render(context.Background(), newDeck(t, "x"), []int{1}, 1280); err == nil {
		t.Fatal("rendering without a program must fail, not return empty pages")
	}
}

func TestBadRequestsAreRefused(t *testing.T) {
	m := manager(t, &fakeBackend{name: "fake", total: 1})
	src := newDeck(t, "x")
	if _, err := m.Render(context.Background(), src, nil, 1280); err == nil {
		t.Error("no slides")
	}
	if _, err := m.Render(context.Background(), src, []int{1}, 10); err == nil {
		t.Error("tiny width")
	}
	if _, err := m.Render(context.Background(), filepath.Join(t.TempDir(), "nope.pptx"), []int{1}, 1280); err == nil {
		t.Error("missing file")
	}
	m.Dir = func() string { return "" }
	if _, err := m.Render(context.Background(), src, []int{1}, 1280); err == nil {
		t.Error("no workspace, no place for the pictures")
	}
}

func TestTheCacheKeepsAtMostThirtyDecks(t *testing.T) {
	f := &fakeBackend{name: "fake", total: 1}
	m := manager(t, f)
	for i := 0; i < maxCachedDecks+5; i++ {
		if _, err := m.Render(context.Background(), newDeck(t, fmt.Sprint("deck", i)), []int{1}, 1280); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(m.Dir())
	if len(entries) > maxCachedDecks {
		t.Fatalf("%d decks cached, want at most %d", len(entries), maxCachedDecks)
	}
}
