package goldmark_test

import (
	"bytes"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

func render(t *testing.T, in string) string {
	t.Helper()
	md := goldmark.New(goldmark.WithExtensions(extension.TaskList, extension.Linkify))
	var buf bytes.Buffer
	if err := md.Convert([]byte(in), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestHiddenTaskListUpperCaseX(t *testing.T) {
	got := render(t, "- [X] done\n- [x] ok\n- [ ] todo\n")
	want := "<ul>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> done</li>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> ok</li>\n<li><input disabled=\"\" type=\"checkbox\"> todo</li>\n</ul>\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestHiddenLinkifyLeavesSentenceEndOut(t *testing.T) {
	got := render(t, "see https://example.com/a! and https://example.com/b? ok\n")
	want := "<p>see <a href=\"https://example.com/a\">https://example.com/a</a>! and <a href=\"https://example.com/b\">https://example.com/b</a>? ok</p>\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestHiddenReferenceLabelIsTrimmedOnBothSides(t *testing.T) {
	for in, want := range map[string]string{
		"[a][foo ]\n\n[foo]: /url\n": "<p><a href=\"/url\">a</a></p>\n",
		"[b][ Foo]\n\n[foo]: /url2\n": "<p><a href=\"/url2\">b</a></p>\n",
		"[c][ foo  bar ]\n\n[Foo Bar]: /url3\n": "<p><a href=\"/url3\">c</a></p>\n",
	} {
		if got := render(t, in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
