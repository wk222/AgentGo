package officedoc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentgo/internal/officedoc/render"
)

// TestEditedDeckOpensInARealProgram edits a deck with every operation and lets
// the installed WPS or PowerPoint draw it. It starts that program, so it only
// runs on request:
//
//	OFFICEDOC_RENDER_LIVE=1 go test -run TestEditedDeckOpensInARealProgram ./internal/officedoc
//
// OFFICEDOC_RENDER_LIVE_OUT=<dir> keeps the pictures for a look.
func TestEditedDeckOpensInARealProgram(t *testing.T) {
	if os.Getenv("OFFICEDOC_RENDER_LIVE") == "" {
		t.Skip("set OFFICEDOC_RENDER_LIVE=1 to drive the installed presentation program")
	}
	root := t.TempDir()
	m := &render.Manager{Dir: func() string { return filepath.Join(root, ".agentgo", "render") }, Backends: render.DefaultBackends()}
	if !m.Available() {
		t.Skip("no presentation program registered")
	}
	ts, err := Tools(Env{Resolve: jailTo(root), Render: m, RenderTimeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, root)
	f := &editFixture{root: root, ts: ts, rel: "decks/review.pptx"}
	created, err := run(t, ToolCreatePptx, ts, sampleDeck())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(created), &f.out); err != nil {
		t.Fatal(err)
	}
	chart := f.slideOf(t, "覆盖率逐季提升")
	if _, err := f.edit(t,
		map[string]any{"op": "replace_text", "find": "覆盖率", "replace": "覆盖水平"},
		map[string]any{"op": "set_text", "slide": 1, "shape": "title", "text": "编辑后的标题"},
		map[string]any{"op": "set_notes", "slide": 3, "text": "新备注"},
		map[string]any{"op": "set_chart_data", "slide": chart, "categories": []string{"一", "二", "三", "四", "五"},
			"series": []map[string]any{{"name": "覆盖水平", "values": []float64{97, 98, 98.5, 99, 99.4}}}},
		map[string]any{"op": "duplicate_slide", "slide": chart, "to": 2},
		map[string]any{"op": "move_slide", "slide": 3, "to": 5},
		map[string]any{"op": "delete_slide", "slide": 4},
	); err != nil {
		t.Fatal(err)
	}
	raw, err := run(t, ToolRenderPptx, ts, map[string]any{"relative_path": "decks/edited.pptx"})
	if err != nil {
		t.Fatal(err)
	}
	var out renderPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if want := len(f.inspect(t, "decks/edited.pptx").Items); out.Slides == 0 || len(out.Pages) == 0 || want == 0 {
		t.Fatalf("render output: %+v", out)
	}
	if dir := os.Getenv("OFFICEDOC_RENDER_LIVE_OUT"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		for _, p := range out.Pages {
			b, err := os.ReadFile(p.PNG)
			if err != nil {
				b, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(p.PNG)))
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(p.PNG)), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
