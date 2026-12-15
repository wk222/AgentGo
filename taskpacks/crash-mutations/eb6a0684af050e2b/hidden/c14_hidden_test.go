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

// every document that ends right after a token, with no newline: none may crash, and each renders as it would with one
func TestHiddenDocumentsWithoutTrailingNewline(t *testing.T) {
	for in, want := range map[string]string{
		"```":       "<pre><code></code></pre>\n",
		"~~~":       "<pre><code></code></pre>\n",
		"text\n```": "<p>text</p>\n<pre><code></code></pre>\n",
		"1. a\n```": "<ol>\n<li>a</li>\n</ol>\n<pre><code></code></pre>\n",
		"'":         "<p>'</p>\n",
		"x '":       "<p>x '</p>\n",
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%q: panic: %v", in, r)
				}
			}()
			if got := renderAll(t, in); got != want {
				t.Errorf("%q: got %q, want %q", in, got, want)
			}
		}()
	}
}

func TestHiddenApostropheWithoutAnOpeningQuoteStaysStraight(t *testing.T) {
	got := renderAll(t, "<a href=\"hi'> <a href=hi'>")
	want := "<p>&lt;a href=&ldquo;hi&rsquo;&gt; &lt;a href=hi'&gt;</p>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
