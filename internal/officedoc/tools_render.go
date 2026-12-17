package officedoc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ToolRenderPptx draws the slides of a deck as pictures.
const ToolRenderPptx = "render_pptx"

const (
	// maxRenderSlides bounds one call: a picture per slide is what the model goes on to look at, and every one of
	// them is read by a vision model, which is the expensive step.
	maxRenderSlides   = 20
	defaultRenderPx   = 1280
	defaultRenderWait = 2 * time.Minute
)

type renderPptxInput struct {
	RelativePath string `json:"relative_path" jsonschema:"required,description=Workspace-relative path of an existing .pptx file."`
	Slides       string `json:"slides,omitempty" jsonschema:"description=Which slides to draw\\, e.g. 1-3\\,7 (default: the first 20). At most 20 per call."`
	Width        int    `json:"width,omitempty" jsonschema:"description=Picture width in pixels (320-3840\\, default 1280)."`
}

type renderedPage struct {
	Slide int    `json:"slide"`
	PNG   string `json:"png"`
}

type renderPptxOutput struct {
	Path      string         `json:"path"`
	Slides    int            `json:"slides"`
	Program   string         `json:"program,omitempty"`
	Cached    bool           `json:"cached"`
	ElapsedMS int64          `json:"elapsed_ms"`
	Pages     []renderedPage `json:"pages"`
	Next      string         `json:"next"`
}

// renderPptx draws the deck with the installed presentation program. It is the real thing: what comes back is
// what WPS or PowerPoint shows, not the estimate inspect_pptx makes.
func renderPptx(ctx context.Context, env Env, in renderPptxInput) (renderPptxOutput, error) {
	if env.Render == nil {
		return renderPptxOutput{}, errors.New("rendering is switched off")
	}
	pkg, rel, err := openPptx(env, in.RelativePath)
	if err != nil {
		return renderPptxOutput{}, err
	}
	if strings.HasPrefix(rel, builtinPrefix) {
		return renderPptxOutput{}, errors.New("render_pptx draws files of the workspace; a built-in template has no pages to show")
	}
	abs, err := env.Resolve(rel)
	if err != nil {
		return renderPptxOutput{}, err
	}
	total := len(pkg.slideOrder())
	if total == 0 {
		return renderPptxOutput{}, errors.New("the file has no slides")
	}
	slides, err := renderSelection(in.Slides, total)
	if err != nil {
		return renderPptxOutput{}, err
	}
	width := in.Width
	if width == 0 {
		width = defaultRenderPx
	}
	wait := env.RenderTimeout
	if wait <= 0 {
		wait = defaultRenderWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	res, err := env.Render.Render(ctx, abs, slides, width)
	if err != nil {
		return renderPptxOutput{}, err
	}
	out := renderPptxOutput{
		Path: rel, Slides: res.Slides, Program: res.Program, Cached: res.Cached, ElapsedMS: res.Elapsed.Milliseconds(),
		Next: "Look at a picture with vision_advisor (file_path = its png, scenario general) and ask about a concrete defect: " +
			"overlap, text running out of its box, an empty or unbalanced area, low contrast, a logo covered. " +
			"Fix what you find and draw again; stop after two rounds and tell the user what is left. " +
			"If vision_advisor answers that it cannot look at images, no vision model is configured (AGENTGO_VISION_MODEL): say so, and do not count the slide as checked.",
	}
	for _, p := range res.Pages {
		out.Pages = append(out.Pages, renderedPage{Slide: p.Slide, PNG: p.PNG})
	}
	return out, nil
}

// renderSelection turns "1-3,7" into slide numbers; empty means the first slides up to the per-call limit.
func renderSelection(s string, total int) ([]int, error) {
	var picked []int
	if strings.TrimSpace(s) == "" {
		for i := 1; i <= min(total, maxRenderSlides); i++ {
			picked = append(picked, i)
		}
		return picked, nil
	}
	sel, err := parseSlideSelection(s, total)
	if err != nil {
		return nil, err
	}
	for n := range sel {
		picked = append(picked, n)
	}
	sort.Ints(picked)
	if len(picked) > maxRenderSlides {
		return nil, fmt.Errorf("slides %q is %d slides; draw at most %d per call", s, len(picked), maxRenderSlides)
	}
	return picked, nil
}
