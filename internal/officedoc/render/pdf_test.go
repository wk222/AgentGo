package render

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pdfTarget(t *testing.T) string { return filepath.Join(t.TempDir(), "out", "deck.pdf") }

func TestExportPDFWritesACompleteFileAndLeavesNothingElse(t *testing.T) {
	f := &fakeBackend{name: "fake", total: 9, pdf: "%PDF-1.7 body"}
	m := manager(t, f)
	dst := pdfTarget(t)

	res, err := m.ExportPDF(context.Background(), newDeck(t, "x"), dst)
	if err != nil {
		t.Fatal(err)
	}
	if res.Backend != "fake" || res.Program != "fake 1" || res.Slides != 9 || res.Bytes != int64(len("%PDF-1.7 body")) {
		t.Errorf("result: %+v", res)
	}
	if got, _ := os.ReadFile(dst); string(got) != "%PDF-1.7 body" {
		t.Errorf("file = %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) != 1 {
		t.Errorf("the folder holds %d entries, want only the pdf: a temp file was left behind", len(entries))
	}
}

func TestExportPDFReplacesAnOldFileOnlyWithAGoodOne(t *testing.T) {
	dst := pdfTarget(t)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("%PDF-old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A program that says "done" and leaves a stub must not wipe out the earlier export.
	stub := &fakeBackend{name: "fake", total: 1, pdf: "not a pdf"}
	if _, err := manager(t, stub).ExportPDF(context.Background(), newDeck(t, "x"), dst); err == nil || !strings.Contains(err.Error(), "did not write a PDF") {
		t.Fatalf("a stub must be refused: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "%PDF-old" {
		t.Errorf("the earlier file was replaced by a failed export: %q", got)
	}
	empty := &fakeBackend{name: "fake", total: 1, pdf: ""}
	if _, err := manager(t, empty).ExportPDF(context.Background(), newDeck(t, "x"), dst); err == nil {
		t.Error("an empty file must be refused")
	}
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}

	good := &fakeBackend{name: "fake", total: 1, pdf: "%PDF-new"}
	if _, err := manager(t, good).ExportPDF(context.Background(), newDeck(t, "x"), dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "%PDF-new" {
		t.Errorf("file = %q", got)
	}
}

func TestExportPDFSaysSoWhenNoBackendCanDoIt(t *testing.T) {
	no := &fakeBackend{name: "wps", total: 1, pdfErr: ErrPDFUnsupported}
	dst := pdfTarget(t)
	_, err := manager(t, no).ExportPDF(context.Background(), newDeck(t, "x"), dst)
	if !errors.Is(err, ErrPDFUnsupported) || !strings.Contains(err.Error(), "此后端不支持 PDF 导出") || !strings.Contains(err.Error(), "wps") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		t.Error("a failed export left a file")
	}
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) != 0 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestExportPDFTriesTheNextBackendWhenOneCannot(t *testing.T) {
	first := &fakeBackend{name: "first", total: 1, pdfErr: ErrPDFUnsupported}
	gone := &fakeBackend{name: "gone", total: 1, pdfErr: ErrUnavailable}
	off := &fakeBackend{name: "off", total: 1, off: true}
	last := &fakeBackend{name: "last", total: 3, pdf: "%PDF-ok"}
	res, err := manager(t, first, gone, off, last).ExportPDF(context.Background(), newDeck(t, "x"), pdfTarget(t))
	if err != nil || res.Backend != "last" || first.pdfCalls != 1 || gone.pdfCalls != 1 || off.pdfCalls != 0 {
		t.Fatalf("res=%+v err=%v calls=%d/%d/%d", res, err, first.pdfCalls, gone.pdfCalls, off.pdfCalls)
	}
}

func TestExportPDFDoesNotHideARealFailureBehindTheNextBackend(t *testing.T) {
	broken := &fakeBackend{name: "broken", total: 1, pdfErr: errors.New("the program crashed")}
	next := &fakeBackend{name: "next", total: 1, pdf: "%PDF-ok"}
	_, err := manager(t, broken, next).ExportPDF(context.Background(), newDeck(t, "x"), pdfTarget(t))
	if err == nil || !strings.Contains(err.Error(), "crashed") || next.pdfCalls != 0 {
		t.Fatalf("err=%v next called %d times", err, next.pdfCalls)
	}
}

func TestExportPDFWithoutAnyProgramOrADeck(t *testing.T) {
	if _, err := manager(t).ExportPDF(context.Background(), newDeck(t, "x"), pdfTarget(t)); err == nil || !strings.Contains(err.Error(), "install WPS") {
		t.Errorf("no backend: %v", err)
	}
	if _, err := manager(t, &fakeBackend{name: "off", off: true}).ExportPDF(context.Background(), newDeck(t, "x"), pdfTarget(t)); err == nil {
		t.Error("no available backend must be an error")
	}
	if _, err := manager(t, &fakeBackend{name: "f", pdf: "%PDF-"}).ExportPDF(context.Background(), filepath.Join(t.TempDir(), "missing.pptx"), pdfTarget(t)); err == nil {
		t.Error("a missing deck must be an error before any program starts")
	}
	var nilManager *Manager
	if _, err := nilManager.ExportPDF(context.Background(), "a", "b"); err == nil {
		t.Error("a nil manager must be an error, not a panic")
	}
}
