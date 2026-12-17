package coderuntime

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestAmbiguousLiteralNamesTheLines(t *testing.T) {
	_, err := applyEdit("a\nx\nb\nx\nc\nx\n", "x", "y", false, false)
	if !errors.Is(err, errAmbiguousLiteral) || !strings.Contains(err.Error(), "3 times; lines 2, 4, 6") {
		t.Fatalf("got %v", err)
	}
}

func TestAmbiguousLiteralCapsTheList(t *testing.T) {
	content := strings.Repeat("x\n", 40)
	_, err := applyEdit(content, "x", "y", false, false)
	if err == nil || !strings.Contains(err.Error(), "40 times; lines 1, 2, 3, 4, 5, 6 and 34 more") {
		t.Fatalf("got %v", err)
	}
}

func TestAmbiguousTolerantNamesTheLines(t *testing.T) {
	_, err := applyEdit("\tx := 1\ny := 2\n\tx := 1\n", "  x := 1", "z", false, true)
	if !errors.Is(err, errAmbiguousLiteral) || !strings.Contains(err.Error(), "(lines 1, 3)") {
		t.Fatalf("got %v", err)
	}
}

func numbered(from int, lines ...string) string {
	var b strings.Builder
	for i, l := range lines {
		fmt.Fprintf(&b, "%6d\t%s\n", from+i, l)
	}
	return b.String()
}

func TestStripLineNumbers(t *testing.T) {
	got, ok := stripLineNumbers(numbered(12, "a", "", "  b"))
	if !ok || got != "a\n\n  b\n" {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	for name, in := range map[string]string{
		"plain code":         "x := 1\ny := 2\n",
		"gap in numbers":     "     1\ta\n     3\tb\n",
		"one bare line":      "     1\ta\nb\n",
		"empty":              "",
		"number without sep": "12 a\n",
	} {
		if _, ok := stripLineNumbers(in); ok {
			t.Errorf("%s: treated as view output", name)
		}
	}
}

func TestApplyEditDropsViewLineNumbers(t *testing.T) {
	content := "func f() {\n\treturn 1\n}\n"
	old := numbered(1, "func f() {", "\treturn 1", "}")
	repl := numbered(1, "func f() {", "\treturn 2", "}")

	got, err := applyEdit(content, old, repl, false, false)
	if err != nil || got.Content != "func f() {\n\treturn 2\n}\n" || !got.Stripped {
		t.Fatalf("got %+v err %v", got, err)
	}
	got, err = applyEdit(content, old, "func f() {\n\treturn 3\n}\n", false, false)
	if err != nil || got.Content != "func f() {\n\treturn 3\n}\n" || !got.Stripped {
		t.Fatalf("plain new_string: got %+v err %v", got, err)
	}
}

func TestLiteralMatchBeatsLineNumberStripping(t *testing.T) {
	content := "     1\ta\n     2\tb\n"
	got, err := applyEdit(content, "     1\ta\n     2\tb\n", "x\n", false, false)
	if err != nil || got.Content != "x\n" || got.Stripped {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestNotFoundExplainsLineNumbers(t *testing.T) {
	_, err := applyEdit("a\nb\n", numbered(1, "zzz", "yyy"), "x", false, false)
	if !errors.Is(err, errNotFound) || !strings.Contains(err.Error(), "line number") {
		t.Fatalf("got %v", err)
	}
}

func TestEditToolReportsDroppedLineNumbers(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.go", "package a\n\nfunc One() {}\n")
	e.view(p)
	wantOK(t, e.call("edit", map[string]any{
		"file_path":  p,
		"old_string": numbered(3, "func One() {}"),
		"new_string": numbered(3, "func Uno() {}"),
	}), "Edited", "line number")
	if got := e.body(p); got != "package a\n\nfunc Uno() {}\n" {
		t.Fatalf("file holds %q", got)
	}
}

func TestEditToolAmbiguityNamesLines(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "x = 1\ny = 1\n")
	e.view(p)
	wantErr(t, e.call("edit", map[string]any{"file_path": p, "old_string": "= 1", "new_string": "= 2"}), "more than one place", "lines 1, 2")
}
