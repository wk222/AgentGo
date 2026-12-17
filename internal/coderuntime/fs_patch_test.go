package coderuntime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func patchOf(lines ...string) string {
	return "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch"
}

func (e *fsEnv) patch(p string, dry ...bool) ToolResult {
	e.t.Helper()
	return e.call("apply_patch", map[string]any{"patch": p, "dry_run": len(dry) > 0 && dry[0]})
}

func TestPatchUpdatesAFileByContext(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.go", "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc Two() int {\n\treturn 2\n}\n")
	e.view(p)
	wantOK(t, e.patch(patchOf(
		"*** Update File: a.go",
		"@@ func Two() int {",
		" func Two() int {",
		"-\treturn 2",
		"+\treturn 22",
		" }",
	)), "Applied the patch", "update")
	if got := e.body(p); got != "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc Two() int {\n\treturn 22\n}\n" {
		t.Fatalf("file holds %q", got)
	}
}

func TestPatchAddsUpdatesMovesAndDeletesInOneCall(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	up := e.seed("up.txt", "one\ntwo\nthree\n")
	mv := e.seed("old/name.txt", "alpha\nbeta\n")
	del := e.seed("gone.txt", "bye\n")
	e.view(up)
	e.view(mv)
	e.view(del)
	wantOK(t, e.patch(patchOf(
		"*** Add File: sub/new.txt",
		"+hello",
		"+world",
		"*** Update File: up.txt",
		" one",
		"-two",
		"+TWO",
		" three",
		"*** Update File: old/name.txt",
		"*** Move to: moved/name.txt",
		" alpha",
		"-beta",
		"+BETA",
		"*** Delete File: gone.txt",
	)), "add", "update", "move", "delete")
	if got := e.body(e.path("sub/new.txt")); got != "hello\nworld\n" {
		t.Fatalf("added file holds %q", got)
	}
	if got := e.body(up); got != "one\nTWO\nthree\n" {
		t.Fatalf("updated file holds %q", got)
	}
	if got := e.body(e.path("moved/name.txt")); got != "alpha\nBETA\n" {
		t.Fatalf("moved file holds %q", got)
	}
	for _, gone := range []string{mv, del} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s should be gone: %v", gone, err)
		}
	}
}

func TestPatchIsAtomic(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	a := e.seed("a.txt", "a1\na2\n")
	b := e.seed("b.txt", "b1\nb2\n")
	e.view(a)
	e.view(b)
	wantErr(t, e.patch(patchOf(
		"*** Update File: a.txt",
		"-a1",
		"+A1",
		"*** Update File: b.txt",
		"-no such line",
		"+x",
	)), "hunk 1 of", "b.txt", "nothing was written")
	if e.body(a) != "a1\na2\n" || e.body(b) != "b1\nb2\n" {
		t.Fatal("a failed patch must change no file")
	}
}

func TestPatchNeedsExistingFilesViewed(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "x\n")
	wantErr(t, e.patch(patchOf("*** Update File: a.txt", "-x", "+y")), "not been viewed")
	wantErr(t, e.patch(patchOf("*** Delete File: a.txt")), "not been viewed")
	if e.body(p) != "x\n" {
		t.Fatal("nothing may change")
	}
}

func TestPatchDryRunShowsDiffAndWritesNothing(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "x\ny\n")
	e.view(p)
	wantOK(t, e.patch(patchOf("*** Update File: a.txt", " x", "-y", "+Y"), true), "Dry run", "+Y")
	if e.body(p) != "x\ny\n" {
		t.Fatal("a dry run must not write")
	}
}

func TestPatchHunksApplyInOrderAndHeaderPicksTheSpot(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "id\nA\nid\nB\nid\nC\n")
	e.view(p)
	wantOK(t, e.patch(patchOf(
		"*** Update File: a.txt",
		"@@ B",
		" id",
		"-C",
		"+c",
	)), "Applied")
	if got := e.body(p); got != "id\nA\nid\nB\nid\nc\n" {
		t.Fatalf("file holds %q", got)
	}

	q := e.seed("b.txt", "k\nv\nk\nv\n")
	e.view(q)
	r := e.patch(patchOf("*** Update File: b.txt", " k", "-v", "+V"))
	wantOK(t, r, "matched 2 places", "line 1")
	if got := e.body(q); got != "k\nV\nk\nv\n" {
		t.Fatalf("file holds %q", got)
	}
}

func TestPatchToleratesIndentAndKeepsContextText(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.go", "func f() {\n\tif x {\n\t\tsay(\u201chi\u201d)\n\t\treturn 1\n\t}\n}\n")
	e.view(p)
	wantOK(t, e.patch(patchOf(
		"*** Update File: a.go",
		" if x {",
		"     say(\"hi\")",
		"-    return 1",
		"+    return 2",
		" }",
	)), "Applied", "Note")
	got := e.body(p)
	if got != "func f() {\n\tif x {\n\t\tsay(\u201chi\u201d)\n\t\treturn 2\n\t}\n}\n" {
		t.Fatalf("file holds %q", got)
	}
}

func TestPatchKeepsCRLF(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "a\r\nb\r\nc\r\n")
	e.view(p)
	wantOK(t, e.patch(patchOf("*** Update File: a.txt", " a", "-b", "+B", " c")), "Applied")
	if got := e.body(p); got != "a\r\nB\r\nc\r\n" {
		t.Fatalf("file holds %q", got)
	}
}

func TestPatchAppendAndEndOfFile(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	a := e.seed("a.txt", "x\ny\n")
	e.view(a)
	wantOK(t, e.patch(patchOf("*** Update File: a.txt", "+tail")), "Applied")
	if got := e.body(a); got != "x\ny\ntail\n" {
		t.Fatalf("appended file holds %q", got)
	}
	b := e.seed("b.txt", "x\ny\nx\ny\n")
	e.view(b)
	wantOK(t, e.patch(patchOf("*** Update File: b.txt", " x", "-y", "+Y", "*** End of File")), "Applied")
	if got := e.body(b); got != "x\ny\nx\nY\n" {
		t.Fatalf("end-of-file hunk landed elsewhere: %q", got)
	}
}

func TestPatchRefusals(t *testing.T) {
	e := newFSEnv(t, FSOptions{})
	p := e.seed("a.txt", "x\n")
	e.view(p)
	cases := map[string]struct{ patch, want string }{
		"no begin":        {"*** Update File: a.txt\n-x\n+y\n*** End Patch", "must start with"},
		"no end":          {"*** Begin Patch\n*** Update File: a.txt\n-x\n+y", "must end with"},
		"add existing":    {patchOf("*** Add File: a.txt", "+z"), "already exists"},
		"same file twice": {patchOf("*** Update File: a.txt", "-x", "+y", "*** Update File: a.txt", "-y", "+z"), "named twice"},
		"bad hunk line":   {patchOf("*** Update File: a.txt", "?x"), "starts with a space"},
		"empty patch":     {patchOf(), "changes no file"},
		"no-op":           {patchOf("*** Update File: a.txt", " x"), "Nothing to do"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			wantErr(t, e.patch(c.patch), c.want)
		})
	}
	if e.body(p) != "x\n" {
		t.Fatal("refused patches must change nothing")
	}
}

func TestPatchDeleteAndMoveCanBeRevertedFromTheJournal(t *testing.T) {
	tools, dir, _ := journalTools(t)
	del := filepath.Join(dir, "gone.txt")
	mv := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(del, []byte("bye\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mv, []byte("keep\nme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTool(t, tools, "view", "s", "v1", map[string]any{"file_path": del})
	runTool(t, tools, "view", "s", "v2", map[string]any{"file_path": mv})
	runTool(t, tools, "apply_patch", "s", "p1", map[string]any{"patch": patchOf(
		"*** Delete File: gone.txt",
		"*** Update File: old.txt",
		"*** Move to: new.txt",
		" keep",
		"-me",
		"+ME",
	)})
	if _, err := os.Stat(del); !os.IsNotExist(err) {
		t.Fatal("gone.txt should be deleted")
	}
	runTool(t, tools, "revert_file_changes", "s", "u1", map[string]any{})
	if read(t, del) != "bye\n" || read(t, mv) != "keep\nme\n" {
		t.Fatalf("revert did not restore: %q %q", read(t, del), read(t, mv))
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("the moved copy should be removed by the revert")
	}
}
