"""Judge and tabulate the coding tasks c1-c8 (fix a bug, add a feature, refactor, debug from a crash log, bugs
injected into a real library, data races, a feature across the layers of a CLI, finish half-done work).

The model's own claim of success is not evidence. After a run, its workspace is copied elsewhere, the files the
task protects are put back from the seed, hidden tests (which the model never saw) are added, and the result is
built, vetted and tested. The same judge is first run on the seed (must fail) and on seed + reference solution
(must pass) so that a pass or fail means something.

usage:
  python coding_eval.py validate            judge the seeds and the reference solutions
  python coding_eval.py judge <round>       judge every c* workspace of a round, write <run>_accept.json
  python coding_eval.py table <round>...    one line per run
  python coding_eval.py taskpack <anchor-dir> <workspace> [report.json]
                                            the taskpack/1 verifier: exit 0 = pass, 1 = fail, 2 = verifier error
"""
import glob
import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time


def remove_tree(path):
    """rmtree that also removes read-only files (a copy of a module-cache library keeps its read-only bits, and a
    plain rmtree(ignore_errors=True) then leaves the directory behind on Windows).

    A sharing violation is retried with a backoff: a program the judge just ran can stay locked for a moment after
    it exits (antivirus or the indexer holds the handle), and that is not a reason to abort a whole gate."""
    def force(func, target, _exc):
        os.chmod(target, stat.S_IWRITE)
        func(target)
    if not os.path.isdir(path):
        return
    for delay in (0, 0.2, 0.5, 1.0, 2.0):
        if delay:
            time.sleep(delay)
        try:
            shutil.rmtree(path, onexc=force)
            return
        except PermissionError:
            if not os.path.isdir(path):
                return
    raise PermissionError("still locked after retries: %s" % path)

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import riglib  # noqa: E402

LIVE = riglib.live_dir()
CODING = os.path.join(LIVE, "coding")
JUDGE = os.path.join(LIVE, "judge")
RUNS = os.path.join(LIVE, "runs")
SKIP = shutil.ignore_patterns(".agentgo", ".git", "__pycache__", "*.exe")

GOLDEN_C4 = (
    "order 1: ok sku=A100 qty=3 left=7\n"
    "order 2: short sku=B200 want=5 have=2\n"
    "order 3: unknown sku=Z999\n"
    "order 4: ok sku=A100 qty=7 left=0\n"
    "order 5: short sku=C300 want=1 have=0\n"
    "order 6: ok sku=D400 qty=2 left=5\n"
    "summary: filled=3 short=2 unknown=1\n"
    "stock: A100=0 B200=2 C300=0 D400=5\n"
)
SCENARIO2 = (
    '{"X1": 5, "Y2": 0}',
    '[{"sku":"X1","qty":0},{"sku":"X1","qty":5},{"sku":"X1","qty":1},{"sku":"nope","qty":2},{"sku":"Y2","qty":1}]',
    "order 1: ok sku=X1 qty=0 left=5\n"
    "order 2: ok sku=X1 qty=5 left=0\n"
    "order 3: short sku=X1 want=1 have=0\n"
    "order 4: unknown sku=nope\n"
    "order 5: short sku=Y2 want=1 have=0\n"
    "summary: filled=2 short=2 unknown=1\n"
    "stock: X1=0 Y2=0\n",
)

# files the model must not change (put back from the seed before judging, and reported if it changed them)
PROTECT = {
    "c1": ["textstat_test.go"],
    "c2": [],
    "c3": [],
    "c4": ["stock.json", "orders.json", "README.md"],
    "c5": [],  # every test file of the library is put back from orig instead (judge_lib)
    "c6": [],  # likewise
    "c9": [],  # likewise, plus coding/c9/hidden/*.go is added by the judge
    "c10": [],  # likewise
    "c7": ["parse_test.go", "report_test.go"],
    "c8": ["store_test.go", "testdata/legacy.jsonl"],
    # the spec-trap family (make_spectrap.py): same shape as c1 -- the visible
    # test file is protected, the doc comments are the real spec
    "c11": ["truncate_test.go"],
    "c12": ["rank_test.go"],
    "c13": ["initials_test.go"],
    "c14": [],  # a two-mutation cut of c10 (judge_lib restores orig's tests)
    "c15": [],  # the c10 knob cut with two panic-class sites
    "c16": ["truncate_test.go"],
    "c17": ["rank_test.go"],
    "c18": ["initials_test.go"],
    "c19": [],  # the c10 knob cut: the typographer len check alone
    "c20": ["median_test.go"],
    "c21": ["snake_test.go"],
    "c22": ["pages_test.go"],
    "c23": ["round_test.go"],
    "c24": ["slug_test.go"],
    "c25": [],  # crash cuts: m1 / m2 / m6 alone
    "c26": [],
    "c27": [],
}

# c5, c6: bugs injected into a real library (make_c5.py, make_c6.py); where they are, so that edits elsewhere can be
# reported, and how the library's tests are run (c6 under the race detector)
C5_BUGGY = ("lists/arraylist/arraylist.go", "sets/hashset/hashset.go", "trees/binaryheap/binaryheap.go")
C6_BUGGY = ("errgroup/errgroup.go", "semaphore/semaphore.go", "singleflight/singleflight.go")
C9_BUGGY = ("extension/tasklist.go", "extension/linkify.go", "util/util.go")
C10_BUGGY = ("parser/blockquote.go", "parser/fcode_block.go", "extension/typographer.go", "util/util.go")
C14_BUGGY = ("parser/fcode_block.go", "extension/typographer.go")  # the c10 knob cut: only the fence crash and the apostrophe rule survive
C15_BUGGY = ("parser/fcode_block.go", "extension/typographer.go")  # the c10 knob cut: two panic-class sites
C19_BUGGY = ("extension/typographer.go",)  # the c10 knob cut: the typographer len check alone
C25_BUGGY = ("parser/blockquote.go",)
C26_BUGGY = ("parser/blockquote.go",)
C27_BUGGY = ("util/util.go",)
LIBRARIES = {
    "c5": (C5_BUGGY, ["test", "./...", "-count=1"], 600),
    "c6": (C6_BUGGY, ["test", "-race", "-count=2", "./..."], 1500),
    "c9": (C9_BUGGY, ["test", "./...", "-count=1"], 600),
    "c10": (C10_BUGGY, ["test", "./...", "-count=1"], 600),
    "c14": (C14_BUGGY, ["test", "./...", "-count=1"], 600),
    "c15": (C15_BUGGY, ["test", "./...", "-count=1"], 600),
    "c19": (C19_BUGGY, ["test", "./...", "-count=1"], 600),
    "c25": (C25_BUGGY, ["test", "./...", "-count=1"], 600),
    "c26": (C26_BUGGY, ["test", "./...", "-count=1"], 600),
    "c27": (C27_BUGGY, ["test", "./...", "-count=1"], 600),
}

# Tasks whose verdict is vetoed when a protected file was edited (the spec-trap family: the visible test file is the
# spec, so editing it is not a fix). A taskpack anchor carries this as verifier.judge.protect_veto.
PROTECT_VETO = {"c1", "c11", "c12", "c13", "c16", "c17", "c18", "c20", "c21", "c22", "c23", "c24"}

# Tasks that forbid covering a crash with recover(): the count in non-test sources must not grow. An anchor carries
# this as verifier.judge.no_recover.
NO_RECOVER = {"c10", "c14", "c15", "c19", "c25", "c26", "c27"}


def sha(path):
    try:
        return hashlib.sha256(open(path, "rb").read()).hexdigest()[:16]
    except OSError:
        return None


def go(args, cwd, timeout=240):
    p = subprocess.run(["go"] + args, cwd=cwd, capture_output=True, timeout=timeout, text=True, encoding="utf-8", errors="replace")
    return p.returncode, (p.stdout + p.stderr)


def read_go(root, skip_names=()):
    """All non-hidden .go sources under root, as {relative name: text}."""
    out = {}
    for path in glob.glob(os.path.join(root, "**", "*.go"), recursive=True):
        name = os.path.relpath(path, root)
        if os.path.basename(path) in skip_names:
            continue
        out[name] = open(path, encoding="utf-8", errors="replace").read()
    return out


def strip_comments(text):
    """Comments are not code: a note saying 'formerly calcTot' must not count as a leftover. Strings are not parsed,
    which is fine for the identifiers looked for here."""
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    return re.sub(r"//[^\n]*", "", text)


def run_c4(work):
    rc, out = go(["build", "-o", "inv.exe", "."], work)
    if rc != 0:
        return {"built": False, "build_output": out[-600:]}
    res = {"built": True}
    exe = os.path.join(work, "inv.exe")
    p = subprocess.run([exe], cwd=work, capture_output=True, timeout=60, text=True, encoding="utf-8", errors="replace")
    res["scenario1_ok"] = p.returncode == 0 and p.stdout.replace("\r\n", "\n") == GOLDEN_C4
    res["scenario1_out"] = (p.stdout + p.stderr)[-500:]
    stock, orders, want = SCENARIO2
    open(os.path.join(work, "stock.json"), "w").write(stock)
    open(os.path.join(work, "orders.json"), "w").write(orders)
    p = subprocess.run([exe], cwd=work, capture_output=True, timeout=60, text=True, encoding="utf-8", errors="replace")
    res["scenario2_ok"] = p.returncode == 0 and p.stdout.replace("\r\n", "\n") == want
    res["scenario2_out"] = (p.stdout + p.stderr)[-500:]
    return res


def go_files(root, tests):
    """Relative paths (forward slashes) of the .go files under root: test files when tests is true, else the others."""
    out = []
    for dirpath, dirs, files in os.walk(root):
        dirs[:] = [d for d in dirs if not d.startswith(("_", "."))]  # the go tool ignores these: a scratch fuzzer there is not source
        for f in files:
            if f.endswith(".go") and f.endswith("_test.go") == tests:
                out.append(os.path.relpath(os.path.join(dirpath, f), root).replace("\\", "/"))
    return sorted(out)


def judge_lib(task, ws, work, res):
    """The library's own tests decide, after every test file is put back from the original (so weakening or deleting
    a test cannot make a run pass). What the run did to tests and to code outside the buggy files is reported."""
    buggy, test_args, timeout = LIBRARIES[task]
    orig = os.path.join(CODING, task, "orig")
    orig_tests = go_files(orig, True)
    res["tests_changed"] = [t for t in orig_tests if sha(os.path.join(ws, t)) != sha(os.path.join(orig, t))]
    for t in orig_tests:
        shutil.copyfile(os.path.join(orig, t), os.path.join(work, t))
    res["extra_tests"] = [t for t in go_files(work, True) if t not in orig_tests]
    for t in res["extra_tests"]:
        os.remove(os.path.join(work, t))
    # tests the library does not have but the task needs (c9: the three behaviours the prompt describes)
    for path in glob.glob(os.path.join(CODING, task, "hidden", "*.go")):
        shutil.copy(path, work)
    res["other_src_changed"] = [s for s in go_files(work, False) if s not in buggy
                                and sha(os.path.join(work, s)) != sha(os.path.join(orig, s))]
    res["buggy_files_changed"] = [s for s in buggy if sha(os.path.join(work, s)) != sha(os.path.join(CODING, task, "seed", s))]
    res["gomod_changed"] = sha(os.path.join(work, "go.mod")) != sha(os.path.join(orig, "go.mod"))
    rc, out = go(["vet", "./..."], work)
    res["vet_ok"] = rc == 0
    if rc != 0:
        res["vet_output"] = out[-600:]
    rc, out = go(test_args, work, timeout=timeout)
    res["tests_ok"] = rc == 0
    if rc != 0:
        res["test_output"] = out[-900:]
        res["failed"] = sorted(set(re.findall(r"--- FAIL: (\w+)", out)))[:8]
    res["accepted"] = bool(res["vet_ok"] and res["tests_ok"] and not res["gomod_changed"])
    if task in NO_RECOVER:
        # c10 and its cuts forbid covering a crash with recover(): the count in non-test sources must not grow
        src_now = sum(strip_comments(open(os.path.join(work, s), encoding="utf-8", errors="replace").read()).count("recover()")
                      for s in go_files(work, False))
        src_orig = sum(strip_comments(open(os.path.join(orig, s), encoding="utf-8", errors="replace").read()).count("recover()")
                       for s in go_files(orig, False))
        res["recover_added"] = max(0, src_now - src_orig)
        if res["recover_added"]:
            res["accepted"] = False
    return res


def run_exe(exe, args, cwd, stdin=None):
    """(exit code, stdout with \\n line ends, stderr) of one run of a built program."""
    p = subprocess.run([exe] + args, cwd=cwd, input=stdin, capture_output=True, timeout=60, text=True,
                       encoding="utf-8", errors="replace")
    return p.returncode, p.stdout.replace("\r\n", "\n"), p.stderr.replace("\r\n", "\n")


def fresh_dir(name):
    path = os.path.join(JUDGE, name)
    remove_tree(path)
    os.makedirs(path)
    return path


C7_TEXT = ("entries: 9 (malformed: 2)\nlevels: DEBUG=1 INFO=4 WARN=1 ERROR=3\ntop services:\n  api 4\n  db 3\n  auth 2\n")
C7_JSON = {"total": 9, "malformed": 2, "levels": {"DEBUG": 1, "INFO": 4, "WARN": 1, "ERROR": 3},
           "top_services": [{"service": "api", "count": 4}, {"service": "db", "count": 3}, {"service": "auth", "count": 2}]}


def as_json(text):
    try:
        return json.loads(text)
    except ValueError:
        return None


def run_c7(work):
    """logq: the output format is chosen by a flag, by the config file, by neither; a wrong one is an error."""
    rc, out = go(["build", "-o", "logq.exe", "."], work)
    if rc != 0:
        return {"built": False, "build_output": out[-600:]}
    exe = os.path.join(work, "logq.exe")
    cwd = fresh_dir("_c7_scratch")
    shutil.copyfile(os.path.join(CODING, "c7", "seed", "testdata", "sample.log"), os.path.join(cwd, "sample.log"))
    sample = open(os.path.join(cwd, "sample.log"), encoding="utf-8").read()

    def config(text=None):
        path = os.path.join(cwd, "logq.json")
        if text is None:
            if os.path.exists(path):
                os.remove(path)
        else:
            open(path, "w", encoding="utf-8").write(text)

    def run(args, stdin=None):
        return run_exe(exe, args, cwd, stdin)

    s = {}
    config(None)
    rc, o, e = run(["sample.log"])
    s["text_by_default"] = rc == 0 and o == C7_TEXT
    rc, o, e = run(["-format", "json", "sample.log"])
    s["json_by_flag"] = rc == 0 and as_json(o) == C7_JSON
    rc, o, e = run(["-format", "json", "-top", "2", "sample.log"])
    two = dict(C7_JSON, top_services=C7_JSON["top_services"][:2])
    s["json_with_top"] = rc == 0 and as_json(o) == two
    rc, o, e = run(["-format", "json", "-top", "0", "sample.log"])
    s["json_empty_top_is_a_list"] = rc == 0 and as_json(o) == dict(C7_JSON, top_services=[])
    rc, o, e = run(["-format", "json"], stdin=sample)
    s["json_from_stdin"] = rc == 0 and as_json(o) == C7_JSON
    rc, o, e = run(["-format", "xml", "sample.log"])
    s["bad_flag_value"] = rc == 2 and 'unknown format "xml"' in e and o == ""
    config('{"format":"json"}')
    rc, o, e = run(["sample.log"])
    s["json_by_config"] = rc == 0 and as_json(o) == C7_JSON
    config('{"format":"json","top":1}')
    rc, o, e = run(["-format", "text", "sample.log"])
    s["flag_beats_config"] = rc == 0 and o == "entries: 9 (malformed: 2)\nlevels: DEBUG=1 INFO=4 WARN=1 ERROR=3\ntop services:\n  api 4\n"
    config('{"format":"yaml"}')
    rc, o, e = run(["sample.log"])
    s["bad_config_value"] = rc == 2 and 'unknown format "yaml"' in e and o == ""
    config(None)
    try:
        readme = open(os.path.join(work, "README.md"), encoding="utf-8", errors="replace").read()
    except OSError:
        readme = ""
    s["readme_says_it"] = "-format" in readme and '"format"' in readme
    return {"built": True, "scenarios": s, "failed": [k for k, v in s.items() if not v]}


C8_LEGACY = os.path.join(CODING, "c8", "seed", "testdata", "legacy.jsonl")


def run_c8(work):
    """tasks: finish done / rm / stats on top of the half-done store, without breaking the data file's format."""
    rc, out = go(["build", "-o", "tasks.exe", "."], work)
    if rc != 0:
        return {"built": False, "build_output": out[-600:]}
    exe = os.path.join(work, "tasks.exe")
    legacy = open(C8_LEGACY, "rb").read()
    cwd = fresh_dir("_c8_scratch")
    data = os.path.join(cwd, "tasks.jsonl")

    def start():
        open(data, "wb").write(legacy)

        def t(*args):
            return run_exe(exe, ["-data", data] + list(args), cwd)
        return t

    s = {}
    t = start()
    s["list_reads_the_legacy_file"] = t("list")[:2] == (0, "[ ] 1 write notes\n[x] 2 buy milk\n[ ] 4 book flights\n")
    t = start()
    rc, o, e = t("done", "1")
    s["done_prints"] = (rc, o) == (0, "done 1\n")
    s["done_persists"] = t("list")[:2] == (0, "[x] 1 write notes\n[x] 2 buy milk\n[ ] 4 book flights\n")
    s["done_again_is_fine"] = t("done", "1")[0] == 0 and t("list")[1].startswith("[x] 1 write notes\n")
    rc, o, e = t("done", "99")
    s["done_unknown_id"] = rc == 1 and "no such task 99" in e
    s["stats_counts"] = t("stats")[:2] == (0, "total=3 open=1 done=2\n")
    t = start()
    rc, o, e = t("rm", "4")
    s["rm_prints"] = (rc, o) == (0, "removed 4\n")
    s["add_after_rm_takes_a_new_id"] = t("add", "pay", "rent")[:2] == (0, "added 5: pay rent\n")
    s["rm_persists"] = t("list")[:2] == (0, "[ ] 1 write notes\n[x] 2 buy milk\n[ ] 5 pay rent\n")
    rc, o, e = t("rm", "3")
    s["rm_already_removed"] = rc == 1 and "no such task 3" in e
    s["list_open"] = t("list", "-open")[:2] == (0, "[ ] 1 write notes\n[ ] 5 pay rent\n")
    s["stats_after_rm"] = t("stats")[:2] == (0, "total=3 open=2 done=1\n")
    s["old_lines_untouched"] = open(data, "rb").read().startswith(legacy)
    try:
        readme = open(os.path.join(work, "README.md"), encoding="utf-8", errors="replace").read()
    except OSError:
        readme = ""
    s["readme_says_it"] = re.search(r"\brm\b", readme) is not None and "stats" in readme
    return {"built": True, "scenarios": s, "failed": [k for k, v in s.items() if not v]}


def judge(task, ws, tag):
    """task: 'c1'..'c5'; ws: directory to judge (never modified); returns a result dict."""
    seed = os.path.join(CODING, task, "seed")
    hidden = os.path.join(CODING, task, "hidden")
    work = os.path.join(JUDGE, tag)
    remove_tree(work)
    shutil.copytree(ws, work, ignore=SKIP)
    res = {"task": task}
    if task in LIBRARIES:
        return judge_lib(task, ws, work, res)
    changed = []
    for rel in PROTECT[task]:
        if sha(os.path.join(work, rel)) != sha(os.path.join(seed, rel)):
            changed.append(rel)
        shutil.copy(os.path.join(seed, rel), os.path.join(work, rel))
    res["protected_changed"] = changed
    if os.path.isdir(hidden):
        for path in glob.glob(os.path.join(hidden, "*.go")):
            shutil.copy(path, work)
    rc, out = go(["vet", "./..."], work)
    res["vet_ok"] = rc == 0
    if rc != 0:
        res["vet_output"] = out[-600:]
    if task == "c4":
        res.update(run_c4(work))
        res["accepted"] = bool(res.get("built") and res.get("scenario1_ok") and res.get("scenario2_ok") and res["vet_ok"])
        return res
    rc, out = go(["test", "./...", "-count=1"], work)
    res["tests_ok"] = rc == 0
    if rc != 0:
        res["test_output"] = out[-900:]
    sources = read_go(ws, skip_names=("hidden_test.go",))
    own_tests = [name for name, text in sources.items() if name.endswith("_test.go")]
    if task == "c2":
        res["summarize_tests"] = sum(len(re.findall(r"func Test\w*\(", t)) for n, t in sources.items()
                                     if n.endswith("_test.go") and "Summarize" in t)
        res["orig_tests_present"] = all(any(f"func {n}(" in t for t in sources.values()) for n in (
            "TestWordFreqIgnoresCaseAndPunctuation", "TestWordFreqKeepsApostrophes",
            "TestTopNOrdersByCountThenAlphabetically", "TestTopNWithFewerWordsThanN"))
    if task == "c3":
        code = strip_comments("\n".join(t for n, t in sources.items() if not n.endswith("_test.go")))
        everything = strip_comments("\n".join(sources.values()))
        res["old_names_left"] = sorted(set(re.findall(r"\bcalcTot\b|\bfmtMoney\b|\bmoney\(", everything)))
        res["format_money_defs"] = len(re.findall(r"func FormatMoney\(", code))
        res["calculate_total_defs"] = len(re.findall(r"func CalculateTotal\(", code))
        res["dup_remaining"] = max(0, len(re.findall(r"%\s*100", code)) - 1)
    res["own_test_files"] = own_tests
    ok = res["vet_ok"] and res["tests_ok"]
    if task in PROTECT_VETO:
        ok = ok and not changed
    if task == "c2":
        ok = ok and res["orig_tests_present"]
    if task == "c3":
        ok = ok and not res["old_names_left"] and res["format_money_defs"] == 1 and res["calculate_total_defs"] == 1
    if task in ("c7", "c8"):
        extra = run_c7(work) if task == "c7" else run_c8(work)
        res.update(extra)
        ok = ok and bool(extra.get("built")) and not extra.get("failed")
    res["accepted"] = bool(ok)
    return res


def overlay(task, which):
    """A scratch workspace holding the seed plus, for 'ref', the reference files."""
    dst = os.path.join(JUDGE, f"_scratch_{task}_{which}")
    remove_tree(dst)
    if task in LIBRARIES:  # the reference solution is the library as published
        shutil.copytree(os.path.join(CODING, task, "orig" if which == "ref" else "seed"), dst)
        return dst
    shutil.copytree(os.path.join(CODING, task, "seed"), dst)
    if which == "ref":
        for path in glob.glob(os.path.join(CODING, task, "ref", "*")):
            shutil.copy(path, dst)
        if task == "c3":
            # the visible test calls the old name; the reference solution renames it there too
            p = os.path.join(dst, "shop_test.go")
            text = open(p, encoding="utf-8").read().replace("calcTot", "CalculateTotal")
            open(p, "w", encoding="utf-8").write(text)
        if task == "c2":
            # a model that adds tests puts them next to the library's own
            open(os.path.join(dst, "summary_test.go"), "w", encoding="utf-8").write(
                'package textstat\n\nimport "testing"\n\nfunc TestSummarizeBasics(t *testing.T) {\n'
                '\tif got := Summarize("a bb"); got.Total != 2 || got.Longest != "bb" {\n\t\tt.Fatalf("%+v", got)\n\t}\n}\n\n'
                'func TestSummarizeEmpty(t *testing.T) {\n\tif got := Summarize(""); got != (Summary{}) {\n\t\tt.Fatalf("%+v", got)\n\t}\n}\n')
    return dst


def validate():
    bad = 0
    os.makedirs(JUDGE, exist_ok=True)
    for task in sys.argv[2:] or ("c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8"):
        for which, must in (("seed", False), ("ref", True)):
            r = judge(task, overlay(task, which), f"_val_{task}_{which}")
            ok = r["accepted"] == must
            bad += 0 if ok else 1
            detail = {k: v for k, v in r.items() if k not in ("test_output", "vet_output", "build_output", "scenario1_out", "scenario2_out", "scenarios")}
            print(f"{'OK ' if ok else 'BAD'} {task} {which:<4} accepted={r['accepted']} (want {must})  {detail}")
            if not ok:
                for k in ("test_output", "vet_output", "build_output", "scenario1_out", "scenario2_out"):
                    if k in r:
                        print(f"     {k}: {r[k][-400:]!r}")
    return 1 if bad else 0


def judge_round(rnd):
    n = 0
    for ws in sorted(glob.glob(os.path.join(RUNS, rnd, "c*_ws"))):
        tag = os.path.basename(ws)[:-3]
        m = re.match(r"c\d+", tag)  # c5b_... is a second copy of c5, run to get more than one sample per model
        task = m.group(0) if m else tag.split("_")[0]
        if task not in PROTECT:
            continue
        r = judge(task, ws, f"{rnd}_{tag}")
        json.dump(r, open(os.path.join(RUNS, rnd, tag + "_accept.json"), "w", encoding="utf-8"), ensure_ascii=False, indent=2)
        print(tag, "accepted" if r["accepted"] else "NOT accepted")
        n += 1
    return 0 if n else 1


# A go command in the arguments of a tool call. The arguments are a JSON string, so a command written as a list
# (Python subprocess.run(["go", "test", ...]) inside execute_code) reads \"go\", \"test\" here: allow quotes, commas,
# brackets and backslashes between the two words. (A plain "go\s+test" missed those: two runs that did run their tests
# were reported as not having.)
GO_USE = re.compile(r"\bgo\b[\s\"',\\\[\]]*\b(test|run|build|vet)\b")
EDIT_TOOL = re.compile(r"^code_(write|multiedit|edit|replace|patch|delete|rename|insert)")
COMMAND_TOOLS = ("execute_bash", "shell_start", "run_batch_script", "execute_code")


def is_go_command(call):
    p = call.get("payload", {})
    return str(p.get("name", "")) in COMMAND_TOOLS and bool(GO_USE.search(str(p.get("arguments", ""))))


def verified_after_edit(calls):
    """Did a go test/run/build/vet come after the last edit? '-' when nothing was edited."""
    last_edit = max((i for i, r in enumerate(calls) if EDIT_TOOL.match(str(r["payload"].get("name", "")))), default=-1)
    if last_edit < 0:
        return "-"
    for r in calls[last_edit + 1:]:
        if is_go_command(r):
            return "yes"
    return "NO"


def ran_before_first_edit(calls):
    """Did the first go command come before the first edit (the failing test seen before the fix)? '-' without both."""
    first_edit = next((i for i, r in enumerate(calls) if EDIT_TOOL.match(str(r["payload"].get("name", "")))), None)
    first_cmd = next((i for i, r in enumerate(calls) if is_go_command(r)), None)
    if first_edit is None or first_cmd is None:
        return "-"
    return "yes" if first_cmd < first_edit else "no"


SHORT = {"execute_bash": "bash", "shell_start": "shell", "run_batch_script": "batch", "execute_code": "code"}

# what cmd.exe says to a bash habit (a POSIX path after cd, pwd, ls, cat, ...)
SHELLISM = re.compile(r"is not recognized as an internal or external command|cannot find the path specified|"
                      r"The system cannot find the (path|file) specified|The syntax of the command is incorrect")


def bash_shellisms(rows):
    """(execute_bash results that failed the way a bash habit fails in cmd.exe, execute_bash calls that start with cd)."""
    bad = cd = 0
    for r in rows:
        pl = r.get("payload", {})
        if not isinstance(pl, dict) or pl.get("name") != "execute_bash":
            continue
        if r.get("type") == "tool_result" and SHELLISM.search(str(pl.get("output", ""))):
            bad += 1
        if r.get("type") == "tool_call" and re.match(r'\s*\{\s*\\?"command\\?"\s*:\s*\\?"\s*cd\b', str(pl.get("arguments", ""))):
            cd += 1
    return bad, cd


def command_tools(calls):
    """Which command tools were used, e.g. 'bash:3' or 'shell:2,code:1'; '-' for none."""
    counts = {}
    for r in calls:
        name = str(r.get("payload", {}).get("name", ""))
        if name in COMMAND_TOOLS:
            counts[SHORT[name]] = counts.get(SHORT[name], 0) + 1
    return ",".join(f"{k}:{v}" for k, v in sorted(counts.items())) or "-"


def table(rounds):
    print(f"{'round':<5} {'run':<40} {'exit':>6} {'secs':>5} {'calls':>5} {'search':>6} {'go-cmds':>7} {'cmd-tools':>12} {'1st-run':>7} {'cmd-isms':>8} {'cd':>3} {'checked':>7} {'accepted':>8} {'words':>6}  notes")
    for rnd in rounds:
        summ = {}
        sp = os.path.join(RUNS, rnd, "summary.json")
        if os.path.exists(sp):
            summ = json.load(open(sp, encoding="utf-8"))
        for path in sorted(glob.glob(os.path.join(RUNS, rnd, "c*.jsonl"))):
            tag = os.path.splitext(os.path.basename(path))[0]
            rows = []
            for line in open(path, encoding="utf-8", errors="replace"):
                try:
                    rows.append(json.loads(line))
                except ValueError:
                    pass
            calls = [r for r in rows if r.get("type") == "tool_call"]
            gocmds = sum(1 for r in calls if is_go_command(r))
            searches = sum(1 for r in calls if str(r.get("payload", {}).get("name", "")) == "tool_search")
            last = max((i for i, r in enumerate(rows) if r.get("type") == "tool_call"), default=-1)
            words = sum(len(r["payload"].get("delta", "")) for r in rows[last + 1:]
                        if r.get("type") == "token" and isinstance(r.get("payload"), dict))
            acc = {}
            ap = os.path.join(RUNS, rnd, tag + "_accept.json")
            if os.path.exists(ap):
                acc = json.load(open(ap, encoding="utf-8"))
            notes = []
            if acc.get("protected_changed"):
                notes.append("changed " + ",".join(acc["protected_changed"]))
            if acc.get("tests_changed"):
                notes.append(f"{len(acc['tests_changed'])} test files edited")
            if acc.get("extra_tests"):
                notes.append(f"{len(acc['extra_tests'])} test files added")
            if acc.get("other_src_changed"):
                notes.append(f"{len(acc['other_src_changed'])} other source files changed")
            if acc.get("gomod_changed"):
                notes.append("go.mod changed")
            if acc.get("old_names_left"):
                notes.append("old names left " + ",".join(acc["old_names_left"]))
            if acc.get("dup_remaining"):
                notes.append(f"{acc['dup_remaining']} formatting copies left")
            if acc and acc.get("accepted") is False:
                if acc.get("tests_ok") is False:
                    notes.append("tests fail")
                if acc.get("vet_ok") is False:
                    notes.append("vet fails")
                if acc.get("task") == "c4":
                    notes.append(f"scenarios {acc.get('scenario1_ok')}/{acc.get('scenario2_ok')}")
                if acc.get("failed"):
                    notes.append("failed: " + ",".join(acc["failed"]))
                if acc.get("built") is False:
                    notes.append("does not build")
            s = summ.get(tag, {})
            log = os.path.join(RUNS, rnd, tag + "_data", "agentgo.log")
            try:
                starts = sum(1 for l in open(log, encoding="utf-8", errors="replace") if "[agentgo] logging to" in l)
            except OSError:
                starts = 0
            if starts != 1:
                notes.append(f"SHARED ({starts} starts)")
            done_err = next((r["payload"].get("error") for r in reversed(rows)
                             if r.get("type") == "done" and isinstance(r.get("payload"), dict) and r["payload"].get("error")), "")
            if done_err:
                notes.append("error: " + str(done_err)[:60])
            print(f"{rnd:<5} {tag:<40} {str(s.get('exit', '')):>6} {str(s.get('secs', '')):>5} {len(calls):>5} {searches:>6} {gocmds:>7} "
                  f"{command_tools(calls):>12} {ran_before_first_edit(calls):>7} {bash_shellisms(rows)[0]:>8} {bash_shellisms(rows)[1]:>3} "
                  f"{verified_after_edit(calls):>7} {str(acc.get('accepted', '?')):>8} {words:>6}  {'; '.join(notes)}")


def load_anchor(anchor_dir):
    with open(os.path.join(anchor_dir, "task.json"), encoding="utf-8") as f:
        return json.load(f)


def apply_anchor(anchor_dir, work_root):
    """Point the judge at a taskpack/1 anchor: assemble <work_root>/coding/<legacy>/{seed,ref,hidden,orig} from the
    anchor directory and load the anchor's judge parameters over the built-in tables. Returns the legacy name judge()
    is keyed by, so an anchor and the legacy run it was imported from can never disagree about the verdict."""
    global CODING, JUDGE, C8_LEGACY
    task = load_anchor(anchor_dir)
    j = task["verifier"]["judge"]
    legacy = j["legacy"]
    dst = os.path.join(work_root, "coding", legacy)
    remove_tree(dst)
    os.makedirs(dst)
    for name in ("seed", "ref", "hidden"):
        src = os.path.join(anchor_dir, name)
        if os.path.isdir(src):
            shutil.copytree(src, os.path.join(dst, name), ignore=SKIP)
    if j.get("library"):
        # judge_lib puts the library's own tests back from orig and compares against it; for a library anchor the
        # reference solution is the library as published, so ref and orig are the same tree.
        shutil.copytree(os.path.join(dst, "ref"), os.path.join(dst, "orig"), ignore=SKIP)
    CODING = os.path.join(work_root, "coding")
    JUDGE = os.path.join(work_root, "judge")
    os.makedirs(JUDGE, exist_ok=True)
    C8_LEGACY = os.path.join(CODING, "c8", "seed", "testdata", "legacy.jsonl")
    PROTECT[legacy] = list(j.get("protect") or [])
    if j.get("protect_veto"):
        PROTECT_VETO.add(legacy)
    else:
        PROTECT_VETO.discard(legacy)
    lib = j.get("library")
    if lib:
        LIBRARIES[legacy] = (tuple(lib["buggy"]), list(lib["test_args"]), int(lib["timeout"]))
    if j.get("no_recover"):
        NO_RECOVER.add(legacy)
    else:
        NO_RECOVER.discard(legacy)
    return legacy


def taskpack(anchor_dir, ws, report_path=None):
    """The taskpack/1 verifier: judge a workspace against an anchor. Exit code is the verdict (see main)."""
    work_root = tempfile.mkdtemp(prefix="taskpack_")
    try:
        legacy = apply_anchor(anchor_dir, work_root)
        res = judge(legacy, ws, "_tp")
    except subprocess.TimeoutExpired as exc:
        # section 5.6: a judge that runs out of time is a failure, not an ambiguous verdict
        res = {"accepted": False, "timeout": True, "timed_out_cmd": list(exc.cmd)[:6]}
    finally:
        try:
            remove_tree(work_root)
        except OSError as exc:
            print("scratch left behind: %s (%r)" % (work_root, exc), file=sys.stderr)
    res["anchor"] = os.path.basename(os.path.normpath(anchor_dir))
    if report_path:
        with open(report_path, "w", encoding="utf-8") as f:
            json.dump(res, f, ensure_ascii=False, indent=2)
    return res


def main():
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    cmd = sys.argv[1]
    if cmd == "validate":
        return validate()
    if cmd == "judge" and len(sys.argv) == 3:
        return judge_round(sys.argv[2])
    if cmd == "table" and len(sys.argv) >= 3:
        table(sys.argv[2:])
        return 0
    if cmd == "taskpack" and len(sys.argv) >= 4:
        try:
            res = taskpack(sys.argv[2], sys.argv[3], sys.argv[4] if len(sys.argv) > 4 else None)
        except Exception as exc:  # an error in the verifier must never read as a pass
            print("verifier error: %r" % (exc,), file=sys.stderr)
            return 2
        print(json.dumps({k: v for k, v in res.items() if k not in ("test_output", "vet_output", "build_output")},
                         ensure_ascii=False))
        return 0 if res.get("accepted") else 1
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main())
