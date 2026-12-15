"""Find goldmark mutants that survive `go test ./...` but change the rendering of some input (c9 hard variant).

1. every one-operator mutation of the chosen files is built and run against the library's own tests;
2. each survivor is rendered over a corpus (spec examples, extra cases, the extension tests' inputs, plus a few
   perturbations) with all extensions on, and compared to the original's rendering: a differing input is a witness.
Writes survivors.json: [{file, line, old, new, witness_in, orig_out, mut_out}].

usage: python mut_auto.py <max_mutants>
"""
import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import threading

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import riglib  # noqa: E402

LIVE = riglib.live_dir()
ORIG = os.path.join(LIVE, "coding", "c9", "orig")
WORK = os.path.join(LIVE, "coding", "c9", "_auto")
SURVIVORS = os.path.join(LIVE, "survivors.json")
DONE = os.path.join(LIVE, "mut_auto.done")
FILES = ["parser/link.go", "parser/list.go", "parser/list_item.go", "parser/emphasis.go", "parser/blockquote.go",
         "parser/fcode_block.go", "parser/code_block.go", "parser/setext_headings.go", "parser/atx_heading.go",
         "parser/thematic_break.go", "parser/html_block.go", "parser/raw_html.go", "parser/auto_link.go",
         "parser/code_span.go", "parser/paragraph.go", "parser/delimiter.go", "parser/link_ref.go",
         "parser/parser.go", "extension/table.go", "extension/footnote.go", "extension/definition_list.go",
         "extension/typographer.go", "extension/cjk.go", "extension/strikethrough.go", "renderer/html/html.go",
         "util/util.go", "text/reader.go", "text/segment.go"]
OPS = [(" < ", " <= "), (" <= ", " < "), (" > ", " >= "), (" >= ", " > "), (" == ", " != "), (" != ", " == "),
       (" && ", " || "), (" || ", " && ")]

PROBE = r'''package goldmark_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

func TestProbeCorpus(t *testing.T) {
	var in []string
	b, _ := os.ReadFile(os.Getenv("C9_CORPUS"))
	_ = json.Unmarshal(b, &in)
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList, extension.Footnote, extension.Typographer),
		goldmark.WithParserOptions(parser.WithAttribute(), parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(html.WithUnsafe()),
	)
	out := make([]string, len(in))
	for i, s := range in {
		var buf bytes.Buffer
		func() {
			defer func() {
				if r := recover(); r != nil {
					buf.WriteString("PANIC")
				}
			}()
			_ = md.Convert([]byte(s), &buf)
		}()
		out[i] = buf.String()
	}
	o, _ := json.Marshal(out)
	_ = os.WriteFile(os.Getenv("C9_OUT"), o, 0o644)
}
'''


def rm(p):
    def fix(fn, path, exc):
        os.chmod(path, stat.S_IWRITE)
        fn(path)
    if os.path.exists(p):
        shutil.rmtree(p, onexc=fix)


def run(args, cwd, env=None, timeout=300):
    return subprocess.run(args, cwd=cwd, capture_output=True, text=True, encoding="utf-8", errors="replace",
                          timeout=timeout, env=env)


def corpus():
    cases = []
    spec = json.load(open(os.path.join(ORIG, "_test", "spec.json"), encoding="utf-8"))
    cases += [c["markdown"] for c in spec]
    txt = open(os.path.join(ORIG, "_test", "extra.txt"), encoding="utf-8").read().replace("\r\n", "\n")
    for blk in re.split(r"//= = = = = = = = = = = = = = = = = = = = = = = =//", txt):
        parts = blk.split("//- - - - - - - - -//")
        if len(parts) >= 2:
            cases.append(parts[1].lstrip("\n"))
    # inputs written inline in the extension tests: take every backquoted literal that looks like markdown
    for path in [os.path.join(d, f) for d, _, fs in os.walk(ORIG) for f in fs if f.endswith("_test.go")]:
        src = open(path, encoding="utf-8", errors="replace").read()
        cases += [m for m in re.findall(r"Source:\s*`([^`]*)`", src)]
        cases += [m for m in re.findall(r"Source:\s*\"((?:[^\"\\]|\\.)*)\"", src)]
    extra = []
    for c in cases:  # perturbations: trailing spaces, an indent, tabs, a closing-less variant
        extra += [c.rstrip("\n") + "   \n", c.replace("    ", "\t"), "  " + c.replace("\n", "\n  "), c.rstrip("\n")]
    seen, out = set(), []
    for c in cases + extra:
        if c and c not in seen:
            seen.add(c)
            out.append(c)
    return out


def render(tree, inputs_path, out_path):
    env = dict(os.environ, C9_CORPUS=inputs_path, C9_OUT=out_path)
    open(os.path.join(tree, "zz_probe_test.go"), "w", encoding="utf-8").write(PROBE)
    r = run(["go", "test", "-run", "TestProbeCorpus", "-count=1", "."], tree, env)
    os.remove(os.path.join(tree, "zz_probe_test.go"))
    if r.returncode != 0:
        return None
    return json.load(open(out_path, encoding="utf-8"))


def main():
    limit = int(sys.argv[1])
    rm(WORK)
    shutil.copytree(ORIG, WORK, copy_function=shutil.copyfile)
    inputs = corpus()
    inputs_path = os.path.join(WORK, "..", "_corpus.json")
    json.dump(inputs, open(inputs_path, "w", encoding="utf-8"))
    base = render(WORK, inputs_path, os.path.join(WORK, "..", "_base.json"))
    print("corpus", len(inputs), "base ok", base is not None, flush=True)
    sites = []
    for rel in FILES:
        lines = open(os.path.join(WORK, *rel.split("/")), encoding="utf-8", newline="").read().split("\n")
        for i, line in enumerate(lines):
            code = line.split("//")[0]
            if code.strip().startswith(("*", "/*")):
                continue
            for a, b in OPS:
                if a in code:
                    sites.append((rel, i, a, b))
    print("sites", len(sites), flush=True)
    step = max(1, len(sites) // limit)
    sites = sites[::step][:limit]
    survivors = []
    lock = threading.Lock()
    workers = int(os.environ.get("C9_WORKERS", "6"))
    trees = []
    for w in range(workers):
        t = WORK + f"_w{w}"
        rm(t)
        shutil.copytree(ORIG, t, copy_function=shutil.copyfile)
        trees.append(t)
    todo = list(enumerate(sites))
    done_n = [0]

    def work(w):
        tree = trees[w]
        inp = os.path.join(tree, "..", f"_corpus.json")
        while True:
            with lock:
                if not todo:
                    return
                n, (rel, i, a, b) = todo.pop(0)
            path = os.path.join(tree, *rel.split("/"))
            original = open(path, encoding="utf-8", newline="").read()
            lines = original.split("\n")
            code, sep, comment = lines[i].partition("//")
            lines[i] = code.replace(a, b, 1) + sep + comment
            open(path, "w", encoding="utf-8", newline="").write("\n".join(lines))
            try:
                r = run(["go", "test", "./...", "-count=1", "-timeout", "90s"], tree, timeout=400)
                if r.returncode == 0:
                    got = render(tree, inp, os.path.join(tree, "..", f"_mut{w}.json"))
                    if got is not None:
                        diff = [k for k in range(len(inputs)) if got[k] != base[k]]
                        if diff:
                            k = min(diff, key=lambda j: len(inputs[j]))
                            with lock:
                                survivors.append({"file": rel, "line": i + 1, "old": a.strip(), "new": b.strip(),
                                                  "n_diff": len(diff), "witness_in": inputs[k], "orig_out": base[k],
                                                  "mut_out": got[k]})
                                json.dump(survivors, open(SURVIVORS, "w", encoding="utf-8"),
                                          ensure_ascii=False, indent=1)
                            print(f"[{n}/{len(sites)}] SURVIVOR {rel}:{i + 1} {a.strip()}->{b.strip()} ({len(diff)} inputs differ)", flush=True)
            except subprocess.TimeoutExpired:
                pass  # a mutant that hangs is not a survivor
            finally:
                open(path, "w", encoding="utf-8", newline="").write(original)
                with lock:
                    done_n[0] += 1

    ths = [threading.Thread(target=work, args=(w,)) for w in range(workers)]
    for t in ths:
        t.start()
    for t in ths:
        t.join()
    json.dump(survivors, open(SURVIVORS, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print("done", len(survivors), "survivors of", len(sites), flush=True)
    open(DONE, "w").write("done")


if __name__ == "__main__":
    main()
