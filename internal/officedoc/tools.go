package officedoc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/officedoc/imagegen"
	"agentgo/internal/officedoc/render"
)

// Tool names, as the model sees them.
const (
	ToolCreateDocx  = "create_docx"
	ToolCreateXlsx  = "create_xlsx"
	ToolReadXlsx    = "read_xlsx"
	ToolAnalyzeXlsx = "analyze_xlsx"
	ToolEditXlsx    = "edit_xlsx"
	ToolCreatePptx  = "create_pptx"
	ToolInspectPptx = "inspect_pptx"
	// ToolRenderPptx is declared in tools_render.go, ToolExportPptxPdf in tools_pdf.go.
)

// ReadOnly reports whether the named tool never changes a file; the others
// write inside the workspace and are governed like any file write.
func ReadOnly(name string) bool {
	return name == ToolReadXlsx || name == ToolAnalyzeXlsx || name == ToolInspectPptx || name == ToolRenderPptx
}

// Source names this package's tools in governance audit records.
const Source = "officedoc"

// maxMarkdownBytes bounds one document's source text.
const maxMarkdownBytes = 2 << 20

// Env is what the tools need from the application.
type Env struct {
	// Resolve turns a workspace-relative path into an absolute one inside the
	// current workspace, rejecting absolute paths and escapes. It is called on
	// every use, so a workspace switch needs no rebinding.
	Resolve func(rel string) (string, error)
	// Deliver, when set, is called with the absolute path of every file a writing
	// tool just produced, so it appears in the conversation as a finished file.
	// It is a hook rather than a direct call because the record belongs to a
	// session, which only the application knows. A failure to deliver must not
	// fail the tool: the file exists either way.
	Deliver func(ctx context.Context, absPath, relPath string)
	// Render draws slides with an installed presentation program. Nil: render_pptx reports that rendering is off.
	Render *render.Manager
	// RenderTimeout bounds one render_pptx call; zero means two minutes.
	RenderTimeout time.Duration
	// Images makes pictures with an images API. Nil: generate_image reports that image generation is off.
	Images *imagegen.Client
	// ImageSize is the size generate_image asks for when the model names none; nil or empty means 1792x1024.
	ImageSize func() string
	// ImageTimeout bounds one generate_image call; zero means two minutes.
	ImageTimeout time.Duration
}

type createDocxInput struct {
	RelativePath string `json:"relative_path" jsonschema:"required,description=Workspace-relative path of the .docx to create (e.g. reports/weekly.docx). The .docx extension is added when missing."`
	Markdown     string `json:"markdown" jsonschema:"required,description=Document content as Markdown: # headings (1-6)\\, paragraphs\\, **bold**\\, *italic*\\, ~~strike~~\\, inline code\\, links\\, nested - bullets and 1. numbered lists\\, | tables |\\, fenced code\\, > quotes\\, --- rules. A line with only <!-- pagebreak --> starts a new page."`
	Title        string `json:"title,omitempty" jsonschema:"description=Document title for the file properties. Defaults to the first heading."`
	Overwrite    bool   `json:"overwrite,omitempty" jsonschema:"description=Replace the file if it exists. Default false: an existing file is an error."`
}

type createXlsxInput struct {
	RelativePath string        `json:"relative_path" jsonschema:"required,description=Workspace-relative path of the .xlsx to create (e.g. data/budget.xlsx). The .xlsx extension is added when missing."`
	Sheets       []xlsxSheetIn `json:"sheets" jsonschema:"required,description=Worksheets in order. Each has a name and rows (a list of rows; each row a list of cell values)."`
	Overwrite    bool          `json:"overwrite,omitempty" jsonschema:"description=Replace the file if it exists. Default false: an existing file is an error."`
}

type xlsxSheetIn struct {
	Name   string  `json:"name" jsonschema:"description=Sheet name (max 31 chars)."`
	Rows   [][]any `json:"rows" jsonschema:"required,description=Rows of cells. Numbers and booleans stay typed; strings are text; null is an empty cell; a string starting with = is a formula (e.g. =SUM(B2:B9))."`
	Header *bool   `json:"header,omitempty" jsonschema:"description=Treat the first row as a header: bold\\, shaded\\, frozen and filterable. Default true."`
}

type createOutput struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	Detail string `json:"detail"`
}

// Tools returns the document-generation tools.
func Tools(env Env) ([]tool.BaseTool, error) {
	if env.Resolve == nil {
		return nil, errors.New("officedoc: Resolve is required")
	}
	docx, err := utils.InferTool(ToolCreateDocx,
		"Create a Word (.docx) document in the workspace from Markdown: reports, memos, meeting minutes, proposals. "+
			"Writes a real Word file (headings, lists, tables, bold/italic, code, page breaks) that opens in Word and WPS. "+
			"Fails if the file exists unless overwrite is true.",
		func(ctx context.Context, in createDocxInput) (createOutput, error) {
			return createDocx(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	xlsx, err := utils.InferTool(ToolCreateXlsx,
		"Create an Excel (.xlsx) workbook in the workspace: tables, budgets, schedules, data exports. "+
			"Numbers stay numeric, strings starting with = become formulas, and the first row is styled and frozen as a header. "+
			"Fails if the file exists unless overwrite is true.",
		func(ctx context.Context, in createXlsxInput) (createOutput, error) {
			return createXlsx(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	readX, err := utils.InferTool(ToolReadXlsx,
		"Read an existing Excel (.xlsx) workbook in the workspace: lists every sheet and returns the cell values of a range, "+
			"with formulas calculated and dates/percentages as displayed. Use find to locate text in one or all sheets. "+
			"It also lists the charts on the sheet (anchor cell, type, title, data ranges) so you can tell whether they still match the data. "+
			"Read-only; use it before edit_xlsx and again afterwards to confirm the result.",
		func(_ context.Context, in readXlsxInput) (readXlsxOutput, error) {
			return readXlsx(env, in)
		})
	if err != nil {
		return nil, err
	}
	analyzeX, err := utils.InferTool(ToolAnalyzeXlsx,
		"Analyze a table in an existing Excel (.xlsx) workbook and calculate exactly: use it for every total, average, count, ranking, "+
			"top/bottom N, list of rows above or below a target, and period-over-period comparison, instead of adding numbers up yourself. "+
			"It finds the header row (title and note rows are skipped), reads percentages and text-typed numbers as numbers (percent columns are in percentage points: 96 means 96%), "+
			"leaves out total rows, and reports blank or unreadable cells so nothing is silently counted as zero. "+
			"Several queries per call: profile (columns, types, values, data problems), aggregate (where / group_by / metrics / having / order_by / limit / rank), "+
			"compare (current vs previous period with change and change %), pivot (a metric by period) and rows (list matching rows). "+
			"Start with a profile if you have not seen the table; its \"stored\" field says how percent and date columns are really stored, which you need before writing formulas. Read-only. Playbook: activate_skill skill:office-xlsx.",
		func(_ context.Context, in analyzeXlsxInput) (analyzeXlsxOutput, error) {
			return analyzeXlsx(env, in)
		})
	if err != nil {
		return nil, err
	}
	editX, err := utils.InferTool(ToolEditXlsx,
		"Edit an existing Excel (.xlsx) workbook: set cells and formulas, fill ranges, add/rename/delete sheets, insert/delete rows, "+
			"fill a formula down a column, format cells (bold, colours, number format, borders), colour cells by a rule (conditional formatting), column widths, merge, freeze panes, filters, and add or delete charts. "+
			"Existing charts keep their data ranges when rows move: read_xlsx lists them, and a chart that no longer fits is rebuilt with delete_chart then add_chart. "+
			"All operations are applied together or not at all. An in-place edit first leaves a timestamped backup copy next to the file. "+
			"Playbook: activate_skill skill:office-xlsx.",
		func(_ context.Context, in editXlsxInput) (editXlsxOutput, error) {
			return editXlsx(env, in)
		})
	if err != nil {
		return nil, err
	}
	pptx, err := utils.InferTool(ToolCreatePptx,
		"Create a PowerPoint (.pptx) deck in the workspace from a structured outline: automatic cover, bullet, two-column, table "+
			"(long tables are split over slides), native editable charts, key-number cards, timeline, picture and section slides, with speaker notes. "+
			"A free-form svg slide (flow charts, diagrams, cards) takes a constrained SVG and becomes native editable shapes, not a picture. "+
			"Text is sized to fit and the look comes from a theme (blue, mobile, green, red, gray). Opens in PowerPoint and WPS. "+
			"Write slide titles as conclusions, keep to about 7 points per slide, and put numbers in chart/table/stats slides rather than prose. "+
			"The reply lists warnings (text that does not fit): fix them, then check the file with inspect_pptx. "+
			"For a new deck, first read the playbook with activate_skill skill:office-pptx. "+
			"Fails if the file exists unless overwrite is true.",
		func(_ context.Context, in createPptxInput) (createPptxOutput, error) {
			return createPptx(env, in)
		})
	if err != nil {
		return nil, err
	}
	inspect, err := utils.InferTool(ToolInspectPptx,
		"Read an existing PowerPoint (.pptx) file in the workspace and describe every slide: layout, title, text, tables, charts "+
			"(type, categories, series values), picture count and speaker notes, then check the layout: missing titles, text that "+
			"overflows its box, text below 10 pt, shapes off the slide or overlapping, empty or very dense slides. "+
			"With styles=true it also reports the look of every shape (position and size in svg px, fill and line colour, font size, "+
			"colour, weight and typefaces), resolved through the layout, master and theme, so a new deck can match an existing one. "+
			"Read-only; run it on a deck made by create_pptx (or any deck) and fix what it reports.",
		func(_ context.Context, in inspectPptxInput) (inspectPptxOutput, error) {
			return inspectPptx(env, in)
		})
	if err != nil {
		return nil, err
	}
	renderTool, err := utils.InferTool(ToolRenderPptx,
		"Draw the slides of an existing PowerPoint (.pptx) file as pictures with the installed WPS or PowerPoint, so you can see the "+
			"real result instead of inspect_pptx's estimate. Returns one png path per slide; open a picture with vision_advisor to check "+
			"overlap, text outside its box, empty or lopsided areas, contrast and covered logos. Unchanged decks are served from a cache. "+
			"Use it after create_pptx and after every fix; stop after two rounds of fixing. Read-only for the deck.",
		func(ctx context.Context, in renderPptxInput) (renderPptxOutput, error) {
			return renderPptx(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	pdfTool, err := utils.InferTool(ToolExportPptxPdf,
		"Save an existing PowerPoint (.pptx) deck as a PDF in the workspace, made by the installed WPS or PowerPoint so the pages look like the slides "+
			"do there. The deck itself is not changed. Use it when the user wants a file to print, mail or hand out. Returns the PDF's path, page count and size. "+
			"Fails if the PDF exists unless overwrite is true. A presentation program without PDF export says so and writes nothing.",
		func(ctx context.Context, in exportPptxPdfInput) (exportPptxPdfOutput, error) {
			return exportPptxPdf(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	editP, err := utils.InferTool(ToolEditPptx,
		"Edit an existing PowerPoint (.pptx) deck in place without rebuilding it: replace text everywhere (a phrase split over differently formatted runs still matches), "+
			"set the text of a title or text box, set speaker notes, delete / move / duplicate slides, swap a picture, and replace the data of a chart (its Edit Data workbook too). "+
			"Everything you do not touch stays byte for byte as the author saved it, so a company template keeps its design. "+
			"All operations are applied together or not at all; an in-place edit first leaves a timestamped backup next to the file. "+
			"Use inspect_pptx first to see slide numbers, titles and charts. To change the look of a slide, or add one, make a new deck with create_pptx instead. "+
			"Playbook: activate_skill skill:office-pptx.",
		func(ctx context.Context, in editPptxInput) (editPptxOutput, error) {
			return editPptx(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	imageTool, err := utils.InferTool(ToolGenerateImage,
		"Make a picture for a slide or document with an image-generation model and save it in the workspace's assets folder "+
			"(a note file with the model and prompt sits beside it). Every new picture is paid for and waits for the user's approval; "+
			"asking again with the same prompt, model and size returns the picture already made, free. "+
			"Returns the picture's path: use it as the image of a create_pptx image slide. Only worth it when the user has no picture of their own. "+
			"Playbook: activate_skill skill:office-pptx.",
		func(ctx context.Context, in generateImageInput) (generateImageOutput, error) {
			return generateImage(ctx, env, in)
		})
	if err != nil {
		return nil, err
	}
	return []tool.BaseTool{docx, xlsx, readX, analyzeX, editX, pptx, inspect, renderTool, pdfTool, editP, imageTool}, nil
}

func createDocx(ctx context.Context, env Env, in createDocxInput) (createOutput, error) {
	if strings.TrimSpace(in.Markdown) == "" {
		return createOutput{}, errors.New("markdown is required")
	}
	if len(in.Markdown) > maxMarkdownBytes {
		return createOutput{}, fmt.Errorf("markdown too large: %d bytes (max %d)", len(in.Markdown), maxMarkdownBytes)
	}
	rel := withExt(in.RelativePath, ".docx")
	abs, err := env.Resolve(rel)
	if err != nil {
		return createOutput{}, err
	}
	d := &Doc{Title: in.Title}
	first := AddMarkdown(d, in.Markdown)
	if d.Title == "" {
		d.Title = first
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		return createOutput{}, err
	}
	if err := writeNew(abs, buf.Bytes(), in.Overwrite); err != nil {
		return createOutput{}, err
	}
	env.deliver(ctx, abs, rel)
	return createOutput{Path: filepath.ToSlash(rel), Bytes: buf.Len(), Detail: fmt.Sprintf("%d blocks", d.Blocks())}, nil
}

func createXlsx(ctx context.Context, env Env, in createXlsxInput) (createOutput, error) {
	if len(in.Sheets) == 0 {
		return createOutput{}, errors.New("sheets is required")
	}
	rel := withExt(in.RelativePath, ".xlsx")
	abs, err := env.Resolve(rel)
	if err != nil {
		return createOutput{}, err
	}
	sheets := make([]Sheet, len(in.Sheets))
	rows := 0
	for i, s := range in.Sheets {
		header := s.Header == nil || *s.Header
		sheets[i] = Sheet{Name: s.Name, Rows: s.Rows, Header: header}
		rows += len(s.Rows)
	}
	var buf bytes.Buffer
	if err := WriteXlsx(&buf, sheets); err != nil {
		return createOutput{}, err
	}
	if err := writeNew(abs, buf.Bytes(), in.Overwrite); err != nil {
		return createOutput{}, err
	}
	env.deliver(ctx, abs, rel)
	return createOutput{Path: filepath.ToSlash(rel), Bytes: buf.Len(), Detail: fmt.Sprintf("%d sheets, %d rows", len(sheets), rows)}, nil
}

// deliver hands a just-written file to the application's delivery hook, if one is set. It is best effort: the document
// exists and the tool reports it either way.
func (e Env) deliver(ctx context.Context, abs, rel string) {
	if e.Deliver == nil {
		return
	}
	e.Deliver(ctx, abs, rel)
}

func withExt(p, ext string) string {
	p = strings.TrimSpace(p)
	if !strings.EqualFold(filepath.Ext(p), ext) {
		p += ext
	}
	return p
}

// writeNew writes data to abs, creating parent directories. An existing file is
// an error unless overwrite is set; the write goes through a temp file so a
// failure never leaves a half-written document behind.
func writeNew(abs string, data []byte, overwrite bool) error {
	if st, err := os.Stat(abs); err == nil {
		if st.IsDir() {
			return fmt.Errorf("%s is a directory", filepath.Base(abs))
		}
		if !overwrite {
			return fmt.Errorf("%s already exists; set overwrite to replace it", filepath.Base(abs))
		}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".officedoc-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(name, abs); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
