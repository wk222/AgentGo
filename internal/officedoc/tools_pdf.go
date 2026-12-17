package officedoc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ToolExportPptxPdf saves a deck as a PDF next to it.
const ToolExportPptxPdf = "export_pptx_pdf"

type exportPptxPdfInput struct {
	RelativePath string `json:"relative_path" jsonschema:"required,description=Workspace-relative path of an existing .pptx file."`
	SaveAs       string `json:"save_as,omitempty" jsonschema:"description=Workspace-relative path of the PDF to write (default: the deck's own name with .pdf). The .pdf extension is added when missing."`
	Overwrite    bool   `json:"overwrite,omitempty" jsonschema:"description=Replace the PDF if it exists. Default false: an existing file is an error."`
}

type exportPptxPdfOutput struct {
	Path      string `json:"path"`
	Slides    int    `json:"slides"`
	Bytes     int64  `json:"bytes"`
	Program   string `json:"program,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

// exportPptxPdf saves the deck as a PDF with the installed WPS or PowerPoint, so the pages look like the slides do
// there. The deck is not touched; the PDF is a new file in the workspace and is governed like any file write.
func exportPptxPdf(ctx context.Context, env Env, in exportPptxPdfInput) (exportPptxPdfOutput, error) {
	if env.Render == nil {
		return exportPptxPdfOutput{}, errors.New("PDF export is switched off")
	}
	pkg, rel, err := openPptx(env, in.RelativePath)
	if err != nil {
		return exportPptxPdfOutput{}, err
	}
	if strings.HasPrefix(rel, builtinPrefix) {
		return exportPptxPdfOutput{}, errors.New("export_pptx_pdf works on files of the workspace; a built-in template has no pages to export")
	}
	if len(pkg.slideOrder()) == 0 {
		return exportPptxPdfOutput{}, errors.New("the file has no slides")
	}
	src, err := env.Resolve(rel)
	if err != nil {
		return exportPptxPdfOutput{}, err
	}
	target := strings.TrimSpace(in.SaveAs)
	if target == "" {
		target = strings.TrimSuffix(rel, filepath.Ext(rel))
	}
	target = withExt(target, ".pdf")
	dst, err := env.Resolve(target)
	if err != nil {
		return exportPptxPdfOutput{}, err
	}
	if st, err := os.Stat(dst); err == nil {
		switch {
		case st.IsDir():
			return exportPptxPdfOutput{}, errors.New(filepath.Base(dst) + " is a directory")
		case !in.Overwrite:
			return exportPptxPdfOutput{}, errors.New(filepath.Base(dst) + " already exists; set overwrite to replace it")
		}
	}

	wait := env.RenderTimeout
	if wait <= 0 {
		wait = defaultRenderWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := env.Render.ExportPDF(ctx, src, dst)
	if err != nil {
		return exportPptxPdfOutput{}, err
	}
	env.deliver(ctx, dst, filepath.ToSlash(target))
	return exportPptxPdfOutput{
		Path: filepath.ToSlash(target), Slides: res.Slides, Bytes: res.Bytes, Program: res.Program,
		ElapsedMS: res.Elapsed.Round(time.Millisecond).Milliseconds(),
	}, nil
}
