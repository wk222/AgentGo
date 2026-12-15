package goldmark_test

import (
	"bytes"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

func renderAll(t *testing.T, in string) string {
	t.Helper()
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList, extension.Footnote, extension.Typographer),
		goldmark.WithParserOptions(parser.WithAttribute(), parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(html.WithUnsafe()),
	)
	var buf bytes.Buffer
	if err := md.Convert([]byte(in), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// the document that ends right after the token, with no newline: it may not crash,
// and it renders as it does with one
func TestHiddenDocumentWithoutTrailingNewline(t *testing.T) {
	in := "  >\n  "
	want := "<blockquote>\n</blockquote>\n"
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%q: panic: %v", in, r)
		}
	}()
	if got := renderAll(t, in); got != want {
		t.Errorf("%q: got %q, want %q", in, got, want)
	}
}
