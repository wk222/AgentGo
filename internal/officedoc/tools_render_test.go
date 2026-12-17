package officedoc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agentgo/internal/officedoc/render"
)

// pageWriter stands in for WPS: it writes a one-byte file per requested slide and remembers what it was asked.
type pageWriter struct {
	slides []int
	width  int
	total  int

	// pdf is what ExportPDF writes (a PDF stub when empty); pdfErr makes it fail.
	pdf     string
	pdfErr  error
	pdfRuns int
}

func (p *pageWriter) Name() string    { return "fake" }
func (p *pageWriter) Available() bool { return true }
func (p *pageWriter) Render(_ context.Context, _, outDir string, slides []int, width int) (render.Output, error) {
	p.slides, p.width = slides, width
	for _, n := range slides {
		name := filepath.Join(outDir, fmt.Sprintf("slide-%03d.png", n))
		if err := os.WriteFile(name, []byte{1}, 0o644); err != nil {
			return render.Output{}, err
		}
	}
	return render.Output{Slides: p.total, Program: "fake 1"}, nil
}

func (p *pageWriter) ExportPDF(_ context.Context, _, dst string) (render.Output, error) {
	p.pdfRuns++
	if p.pdfErr != nil {
		return render.Output{}, p.pdfErr
	}
	body := p.pdf
	if body == "" {
		body = "%PDF-1.7 fake"
	}
	if err := os.WriteFile(dst, []byte(body), 0o644); err != nil {
		return render.Output{}, err
	}
	return render.Output{Slides: p.total, Program: "fake 1"}, nil
}

func renderEnv(t *testing.T, w *pageWriter) (Env, string) {
	t.Helper()
	root, _, _ := buildSampleDeck(t)
	cache := t.TempDir()
	return Env{
		Resolve: jailTo(root),
		Render:  &render.Manager{Dir: func() string { return cache }, Backends: []render.Backend{w}},
	}, "decks/review.pptx"
}

func TestRenderPptxDrawsTheSelectedSlides(t *testing.T) {
	w := &pageWriter{total: 17}
	env, rel := renderEnv(t, w)

	out, err := renderPptx(context.Background(), env, renderPptxInput{RelativePath: rel, Slides: "3,1-2", Width: 960})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.slides, []int{1, 2, 3}) || w.width != 960 {
		t.Fatalf("the program was asked for %v at %d px", w.slides, w.width)
	}
	if len(out.Pages) != 3 || out.Pages[0].Slide != 1 || !filepath.IsAbs(out.Pages[0].PNG) || out.Program != "fake 1" {
		t.Fatalf("output: %+v", out)
	}
	if !strings.Contains(out.Next, "vision_advisor") {
		t.Errorf("the result must say how to look at the pictures: %q", out.Next)
	}
}

func TestRenderPptxDefaultsToTheFirstTwentySlides(t *testing.T) {
	w := &pageWriter{total: 17}
	env, rel := renderEnv(t, w)
	if _, err := renderPptx(context.Background(), env, renderPptxInput{RelativePath: rel}); err != nil {
		t.Fatal(err)
	}
	if len(w.slides) != 17 || w.width != defaultRenderPx {
		t.Fatalf("asked for %d slides at %d px", len(w.slides), w.width)
	}
}

func TestRenderSelectionRefusesWhatItCannotDraw(t *testing.T) {
	if _, err := renderSelection("1-25", 30); err == nil || !strings.Contains(err.Error(), "at most 20") {
		t.Errorf("more than 20 slides in one call: %v", err)
	}
	if _, err := renderSelection("9", 5); err == nil {
		t.Error("a slide the deck does not have")
	}
	if got, err := renderSelection("", 30); err != nil || len(got) != maxRenderSlides {
		t.Errorf("default selection: %v %v", got, err)
	}
}

func TestRenderPptxRefusesWhatItCannotDraw(t *testing.T) {
	w := &pageWriter{total: 1}
	env, rel := renderEnv(t, w)

	off := env
	off.Render = nil
	if _, err := renderPptx(context.Background(), off, renderPptxInput{RelativePath: rel}); err == nil {
		t.Error("rendering switched off must be an error, not an empty result")
	}
	if _, err := renderPptx(context.Background(), env, renderPptxInput{RelativePath: "builtin:company"}); err == nil {
		t.Error("a built-in template has no pages")
	}
	if _, err := renderPptx(context.Background(), env, renderPptxInput{RelativePath: "decks/nope.pptx"}); err == nil {
		t.Error("a missing file")
	}
	if _, err := renderPptx(context.Background(), env, renderPptxInput{RelativePath: "notes.txt"}); err == nil {
		t.Error("not a presentation")
	}
}

func TestRenderPptxIsReadOnlyForTheDeck(t *testing.T) {
	if !ReadOnly(ToolRenderPptx) {
		t.Fatal("render_pptx changes no file of the workspace")
	}
}
