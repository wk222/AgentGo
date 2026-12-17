package officedoc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ToolEditPptx = "edit_pptx"
	maxPptxOps   = 100
)

type editPptxInput struct {
	RelativePath string   `json:"relative_path" jsonschema:"required,description=Workspace-relative path of the existing .pptx to modify."`
	Operations   []pptxOp `json:"operations" jsonschema:"required,description=Edits applied in order on one open deck; slide numbers refer to the deck as it is after the earlier operations. If any fails nothing is saved."`
	SaveAs       string   `json:"save_as,omitempty" jsonschema:"description=Write the result to this new path and leave the original untouched. Fails if that file exists unless overwrite is true."`
	Overwrite    bool     `json:"overwrite,omitempty" jsonschema:"description=With save_as: replace that file if it exists."`
	NoBackup     bool     `json:"no_backup,omitempty" jsonschema:"description=Skip the backup copy that is made before an in-place edit."`
}

// pptxOp is one edit. Which fields matter depends on op.
type pptxOp struct {
	Op         string         `json:"op" jsonschema:"required,description=replace_text | set_text | set_notes | delete_slide | move_slide | duplicate_slide | replace_image | set_chart_data"`
	Slide      int            `json:"slide,omitempty" jsonschema:"description=Slide number (1 = first). replace_text: omit to search every slide."`
	To         int            `json:"to,omitempty" jsonschema:"description=move_slide: the position the slide ends up at. duplicate_slide: the position of the copy (default: right after the original)."`
	Find       string         `json:"find,omitempty" jsonschema:"description=replace_text: the text to find. It may span runs of different formatting. Every occurrence is replaced and the formatting of the first run is kept."`
	Replace    string         `json:"replace,omitempty" jsonschema:"description=replace_text: the new text (empty deletes the match)."`
	Shape      string         `json:"shape,omitempty" jsonschema:"description=Which shape on the slide: title\\, body (the main text placeholder)\\, #<id>\\, a shape name\\, or text that only one shape contains. replace_image and set_chart_data: may be left out when the slide has one picture or chart."`
	Text       string         `json:"text,omitempty" jsonschema:"description=set_text and set_notes: the new text\\, one paragraph per line. The font\\, size and bullet of the first existing paragraph are reused."`
	Image      string         `json:"image,omitempty" jsonschema:"description=replace_image: workspace-relative PNG or JPEG. It is fitted inside the old picture's frame without stretching and any old crop is dropped."`
	Categories []string       `json:"categories,omitempty" jsonschema:"description=set_chart_data: the category labels (x axis or pie slices)."`
	Series     []pptxSeriesIn `json:"series,omitempty" jsonschema:"description=set_chart_data: one entry per series the chart already has\\, in order\\, with one value per category. The chart's embedded workbook (Edit Data) is updated too."`
}

type editPptxOutput struct {
	createOutput
	Backup  string   `json:"backup,omitempty"`
	Results []string `json:"results"`
	Slides  int      `json:"slides"`
	Notes   []string `json:"notes,omitempty"`
	Next    string   `json:"next,omitempty"`
}

func editPptx(ctx context.Context, env Env, in editPptxInput) (editPptxOutput, error) {
	if len(in.Operations) == 0 {
		return editPptxOutput{}, errors.New("operations is required")
	}
	if len(in.Operations) > maxPptxOps {
		return editPptxOutput{}, fmt.Errorf("too many operations: %d (max %d)", len(in.Operations), maxPptxOps)
	}
	rel := strings.TrimSpace(in.RelativePath)
	if isBuiltinRef(rel) {
		return editPptxOutput{}, errors.New("a built-in template is read-only; create_pptx with template makes a deck from it")
	}
	if !strings.EqualFold(filepath.Ext(rel), ".pptx") {
		return editPptxOutput{}, errors.New("relative_path must be a .pptx file")
	}
	srcAbs, err := env.Resolve(rel)
	if err != nil {
		return editPptxOutput{}, err
	}
	st, err := os.Stat(srcAbs)
	if err != nil {
		return editPptxOutput{}, fmt.Errorf("%s: %w", rel, err)
	}
	if st.Size() > maxPptxBytes {
		return editPptxOutput{}, fmt.Errorf("%s is too large to edit (%d MB)", rel, st.Size()>>20)
	}
	data, err := os.ReadFile(srcAbs)
	if err != nil {
		return editPptxOutput{}, err
	}

	dstRel, inPlace := rel, true
	if s := strings.TrimSpace(in.SaveAs); s != "" {
		dstRel, inPlace = withExt(s, ".pptx"), false
	}
	dstAbs, err := env.Resolve(dstRel)
	if err != nil {
		return editPptxOutput{}, err
	}

	pkg, err := openEditPkg(data)
	if err != nil {
		return editPptxOutput{}, err
	}
	ed := &pptxEditor{env: env, pkg: pkg}
	var results []string
	for i, op := range in.Operations {
		msg, err := ed.apply(op)
		if err != nil {
			return editPptxOutput{}, fmt.Errorf("operations[%d] (%s): %w", i, op.Op, err)
		}
		results = append(results, msg)
	}
	if dropped := pkg.collect(); len(dropped) > 0 {
		ed.notes = append(ed.notes, fmt.Sprintf("removed %d part(s) nothing refers to any more (notes, charts, pictures of deleted slides)", len(dropped)))
	}
	refs, err := ed.slideRefs()
	if err != nil {
		return editPptxOutput{}, err
	}
	out, err := pkg.bytes(time.Now().UTC())
	if err != nil {
		return editPptxOutput{}, err
	}

	res := editPptxOutput{Results: results, Slides: len(refs), Notes: ed.notes}
	if inPlace && !in.NoBackup {
		if backup, err := backupFile(srcAbs); err == nil {
			res.Backup = filepath.ToSlash(filepath.Join(filepath.Dir(rel), filepath.Base(backup)))
		}
	}
	if err := writeNew(dstAbs, out, inPlace || in.Overwrite); err != nil {
		return editPptxOutput{}, err
	}
	res.createOutput = createOutput{Path: filepath.ToSlash(dstRel), Bytes: len(out), Detail: fmt.Sprintf("%d operations applied", len(in.Operations))}
	res.Next = "Check the result with inspect_pptx, and with render_pptx when it is available."
	if !inPlace {
		env.deliver(ctx, dstAbs, dstRel)
	}
	return res, nil
}

func (e *pptxEditor) apply(op pptxOp) (string, error) {
	switch strings.ToLower(strings.TrimSpace(op.Op)) {
	case "replace_text":
		return e.replaceText(op)
	case "set_text":
		return e.setText(op)
	case "set_notes":
		return e.setNotes(op)
	case "delete_slide":
		return e.deleteSlide(op)
	case "move_slide":
		return e.moveSlide(op)
	case "duplicate_slide":
		return e.duplicateSlide(op)
	case "replace_image":
		return e.replaceImage(op)
	case "set_chart_data":
		return e.setChartData(op)
	}
	return "", fmt.Errorf("op %q must be one of replace_text, set_text, set_notes, delete_slide, move_slide, duplicate_slide, replace_image, set_chart_data", op.Op)
}
