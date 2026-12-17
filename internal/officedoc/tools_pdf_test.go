package officedoc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"agentgo/internal/governance"
	"agentgo/internal/officedoc/render"
)

func pdfEnv(t *testing.T, w *pageWriter) (env Env, root string, delivered *[]string) {
	t.Helper()
	env, rel := renderEnv(t, w)
	if rel != "decks/review.pptx" {
		t.Fatalf("fixture moved: %s", rel)
	}
	abs, err := env.Resolve(rel)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	env.Deliver = func(_ context.Context, _, rel string) { got = append(got, rel) }
	return env, filepath.Dir(filepath.Dir(abs)), &got
}

func TestExportPptxPdfWritesBesideTheDeckAndLeavesTheDeckAlone(t *testing.T) {
	w := &pageWriter{total: 14}
	env, root, delivered := pdfEnv(t, w)
	deck := filepath.Join(root, "decks", "review.pptx")
	before, _ := os.ReadFile(deck)

	out, err := exportPptxPdf(context.Background(), env, exportPptxPdfInput{RelativePath: "decks/review.pptx"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Path != "decks/review.pdf" || out.Slides != 14 || out.Program != "fake 1" || out.Bytes != int64(len("%PDF-1.7 fake")) {
		t.Errorf("output: %+v", out)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "decks", "review.pdf")); !bytes.HasPrefix(got, []byte("%PDF-")) {
		t.Errorf("the pdf is not there: %q", got)
	}
	if after, _ := os.ReadFile(deck); !bytes.Equal(before, after) {
		t.Error("exporting changed the deck")
	}
	if len(*delivered) != 1 || (*delivered)[0] != "decks/review.pdf" {
		t.Errorf("the finished file must be handed over: %v", *delivered)
	}
}

func TestExportPptxPdfTargetRules(t *testing.T) {
	w := &pageWriter{total: 2}
	env, root, _ := pdfEnv(t, w)
	ctx := context.Background()

	out, err := exportPptxPdf(ctx, env, exportPptxPdfInput{RelativePath: "decks/review.pptx", SaveAs: "handout/q3"})
	if err != nil || out.Path != "handout/q3.pdf" {
		t.Fatalf("the .pdf extension is added and folders are made: %+v %v", out, err)
	}
	runs := w.pdfRuns
	if _, err := exportPptxPdf(ctx, env, exportPptxPdfInput{RelativePath: "decks/review.pptx", SaveAs: "handout/q3.pdf"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("an existing pdf must not be replaced unasked: %v", err)
	}
	if w.pdfRuns != runs {
		t.Error("the program was started although the target was already taken")
	}
	if _, err := exportPptxPdf(ctx, env, exportPptxPdfInput{RelativePath: "decks/review.pptx", SaveAs: "handout/q3.pdf", Overwrite: true}); err != nil {
		t.Errorf("overwrite: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dir.pdf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := exportPptxPdf(ctx, env, exportPptxPdfInput{RelativePath: "decks/review.pptx", SaveAs: "dir.pdf", Overwrite: true}); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("a folder is not a target: %v", err)
	}
	for _, escape := range []string{"../x.pdf", "/abs.pdf", `C:\x.pdf`} {
		if _, err := exportPptxPdf(ctx, env, exportPptxPdfInput{RelativePath: "decks/review.pptx", SaveAs: escape}); err == nil {
			t.Errorf("save_as %q leaves the workspace and must be refused", escape)
		}
	}
}

func TestExportPptxPdfRefusesWhatItCannotExport(t *testing.T) {
	w := &pageWriter{total: 1}
	env, _, _ := pdfEnv(t, w)
	ctx := context.Background()

	off := env
	off.Render = nil
	if _, err := exportPptxPdf(ctx, off, exportPptxPdfInput{RelativePath: "decks/review.pptx"}); err == nil {
		t.Error("export switched off must be an error")
	}
	for name, in := range map[string]exportPptxPdfInput{
		"built-in template": {RelativePath: "builtin:company"},
		"missing file":      {RelativePath: "decks/nope.pptx"},
		"not a deck":        {RelativePath: "notes.txt"},
		"no path":           {},
		"deck escapes":      {RelativePath: "../review.pptx"},
	} {
		if _, err := exportPptxPdf(ctx, env, in); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if w.pdfRuns != 0 {
		t.Errorf("the program was started %d times for requests that cannot work", w.pdfRuns)
	}
}

func TestExportPptxPdfSaysSoWhenTheProgramHasNoPdfExport(t *testing.T) {
	w := &pageWriter{total: 3, pdfErr: render.ErrPDFUnsupported}
	env, root, delivered := pdfEnv(t, w)
	_, err := exportPptxPdf(context.Background(), env, exportPptxPdfInput{RelativePath: "decks/review.pptx"})
	if !errors.Is(err, render.ErrPDFUnsupported) || !strings.Contains(err.Error(), "此后端不支持 PDF 导出") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "decks", "review.pdf")); statErr == nil {
		t.Error("a refused export left a file")
	}
	if len(*delivered) != 0 {
		t.Errorf("nothing was made, so nothing is handed over: %v", *delivered)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "decks")); len(entries) != 1 {
		t.Errorf("the folder holds %v, want only the deck", entries)
	}
}

func TestExportPptxPdfIsAGovernedFileWrite(t *testing.T) {
	if ReadOnly(ToolExportPptxPdf) {
		t.Fatal("export_pptx_pdf creates a file: it must not be declared read-only")
	}
	w := &pageWriter{total: 2}
	env, root, _ := pdfEnv(t, w)
	ts, err := Tools(env)
	if err != nil {
		t.Fatal(err)
	}
	var inner tool.InvokableTool
	for _, bt := range ts {
		if info, _ := bt.Info(context.Background()); info.Name == ToolExportPptxPdf {
			inner = bt.(tool.InvokableTool)
		}
	}
	if inner == nil {
		t.Fatal("Tools() does not offer export_pptx_pdf")
	}
	defer governance.RegisterToolTraits(ToolExportPptxPdf, governance.ToolTraits{Source: Source, Mutating: true, Risk: governance.RiskMedium})()
	q, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	mw := governance.NewGovernanceMiddleware(q, governance.Policy{WorkspaceRoot: root, Control: governance.ControlPolicyFromMode("balanced")})
	ctx := governance.WithCallID(governance.WithSessionID(context.Background(), "s-pdf"), "c-pdf")
	call := func(args string) error {
		_, err := mw.InvokeWithPolicy(ctx, ToolExportPptxPdf, args, func(c context.Context, a string) (string, error) { return inner.InvokableRun(c, a) })
		return err
	}

	// Outside the workspace the policy raises the risk to HIGH and holds the call for approval: the program never
	// starts, and a pdf is not written there.
	outside := filepath.Join(filepath.Dir(root), "elsewhere", "x.pdf")
	_ = call(`{"relative_path":"decks/review.pptx","save_as":` + jsonString(outside) + `}`)
	// Inside: a file write like any other, so it waits for approval in balanced mode, at the declared MEDIUM.
	_ = call(`{"relative_path":"decks/review.pptx"}`)
	if w.pdfRuns != 0 {
		t.Fatal("an export ran before anybody approved it")
	}
	if _, statErr := os.Stat(outside); statErr == nil {
		t.Fatal("a pdf was written outside the workspace")
	}
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 2 {
		t.Fatalf("want two pending approvals: %v %d", err, len(pending))
	}
	var high, medium int
	for _, p := range pending {
		switch {
		case strings.Contains(p.Prompt, "[HIGH RISK]") && strings.Contains(p.Prompt, "elsewhere"):
			high++
		case strings.Contains(p.Prompt, "[MEDIUM RISK]") && !strings.Contains(p.Prompt, "elsewhere"):
			medium++
		}
	}
	if high != 1 || medium != 1 {
		t.Errorf("save_as outside the workspace must be HIGH and a path inside MEDIUM: %v", pending)
	}
}
func jsonString(s string) string {
	b := new(strings.Builder)
	b.WriteByte('"')
	for _, r := range s {
		if r == '\\' || r == '"' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}
