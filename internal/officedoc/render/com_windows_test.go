package render

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestComBackendDrawsARealDeck starts the machine's WPS or PowerPoint, so it only runs on request:
//
//	OFFICEDOC_RENDER_LIVE=1 go test -run TestComBackendDrawsARealDeck ./internal/officedoc/render
func TestComBackendDrawsARealDeck(t *testing.T) {
	if os.Getenv("OFFICEDOC_RENDER_LIVE") == "" {
		t.Skip("set OFFICEDOC_RENDER_LIVE=1 to drive the installed presentation program")
	}
	b := comBackend{}
	if !b.Available() {
		t.Skip("no presentation program registered")
	}
	src, err := filepath.Abs(filepath.Join("..", "testdata", "python-pptx.pptx"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out := t.TempDir()
	res, err := b.Render(ctx, src, out, []int{1}, 960)
	if err != nil {
		t.Fatal(err)
	}
	if res.Slides < 1 || res.Program == "" {
		t.Fatalf("output: %+v", res)
	}
	if st, err := os.Stat(pagePath(out, 1)); err != nil || st.Size() == 0 {
		t.Fatalf("slide 1 was not drawn: %v", err)
	}
}

// TestComBackendExportsARealPDF starts the machine's WPS or PowerPoint, so it only runs on request:
//
//	OFFICEDOC_RENDER_LIVE=1 go test -run TestComBackendExportsARealPDF -v ./internal/officedoc/render
func TestComBackendExportsARealPDF(t *testing.T) {
	if os.Getenv("OFFICEDOC_RENDER_LIVE") == "" {
		t.Skip("set OFFICEDOC_RENDER_LIVE=1 to drive the installed presentation program")
	}
	b := comBackend{}
	if !b.Available() {
		t.Skip("no presentation program registered")
	}
	src, err := filepath.Abs(filepath.Join("..", "testdata", "baselines", "decks", "02-mixed-product.pptx"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Backends: []Backend{b}}
	dst := filepath.Join(t.TempDir(), "deck.pdf")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := m.ExportPDF(ctx, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d slides, %d bytes in %s", res.Program, res.Slides, res.Bytes, res.Elapsed)
	if res.Slides < 1 || res.Bytes < 1000 {
		t.Fatalf("result: %+v", res)
	}
}
