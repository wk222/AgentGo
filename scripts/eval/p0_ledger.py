"""P0 run ledger for the coding live-eval.

Turns the legacy runs under <live>/runs/r*/ into one JSONL ledger with an explicit validity verdict per run, then
reports per-(task, model, arm) pass rates and a headroom class per task. Read-only on runs/; writes only <live>/p0/.

Why it exists: passk.py drops every run whose process exit was not 0. live_run.py records a run killed by the
wall-clock limit as exit "timeout" -- a real failure of the agent, not an infrastructure error -- so dropping it
biases pass rates upward; and a round that exited 0 without doing any work (an endpoint that cannot carry tool
calls) is counted as a failure. Validity has to be explicit, and written down before the numbers are read.

An arm is part of the cell key: a run that carried a library (live_run.py writes <run>_arm.json with the arm name
and the sha of the bytes it installed) is never pooled with a bare run or with another arm, because the whole point
of an arm is that the library is the only thing that differs.

usage:
  python p0_ledger.py overview            per-round counts, models, and the distinct non-zero-exit signatures
  python p0_ledger.py build               write <live>/p0/ledger.jsonl and print counts by validity
  python p0_ledger.py headroom [N] [--task-id] [--by-channel]
                                          per-(task, model, arm) table and a headroom class per task, rounds >= N only;
                                          --task-id keys the cells by the taskpack/1 anchor id instead of the bare
                                          legacy name, which is the only way two budgets of one task stop sharing a cell;
                                          --by-channel also splits the cells by upstream account, which is what the
                                          2026-12-05 registration asks for after c26 passed 5/6 on main and 2/6 on backup
  python p0_ledger.py r0 [N]              the same-arm flip rate inside one
                                          (task_id, exe_sha, library_sha, model, arm, endpoint) group

The data directory is $AGENTGO_LIVE_DIR (default E:\\gosdk\\tmp\\live).
"""
import glob
import hashlib
import json
import os
import re
import sys
import time
from collections import Counter, defaultdict
from math import comb

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "live"))
import riglib  # noqa: E402  (one definition of the live dir and of how a run name is split)

LIVE = riglib.live_dir()
RUNS = os.path.join(LIVE, "runs")
OUT = os.path.join(LIVE, "p0")
ROUND = re.compile(r"^r(\d+)$")
TASK = re.compile(r"^(c\d+)(b?)_")

# Rounds the reports declare void (docs/live-eval-coding-2026-11-27.md). Everything else is judged run by run.
VOID_ROUNDS = {
    "r23": ("gateway_down", "section 25.4: connectex refused, 0-second failures"),
    "r24": ("gateway_down", "section 26.1: r23 and r24 ran while the gateway was off"),
    "r26": ("budget_exhausted", "section 26.4: 429 budget exceeded after 13-18 minutes"),
    "r27": ("auth", "section 27.1: key variable emptied, 401"),
    "r28": ("endpoint_incapable", "section 27.1/27.4: text-protocol endpoint, no tool loop; not agentgo data"),
    "r29": ("endpoint_incapable", "section 27.4: same endpoint after the first fixes; not agentgo data"),
    "r30": ("endpoint_incapable", "section 27.4: same endpoint; not agentgo data"),
    "r31": ("endpoint_incapable", "section 27.4: same endpoint; not agentgo data"),
    # Inferred, not written down as void: r32 ran on :18092 (the new secretary build, a test instance) and r33 on :18090,
    # which still served the old build until the swap; accepted 3/4 vs 1/4 matches the log's "new 3/4, old 1/4" A/B.
    "r33": ("endpoint_incapable", "log, 19:00 section: the old-build arm of the secretary A/B (inferred from port and counts)"),
}

# An infrastructure failure is a run that ended because the gateway or account failed, not because the agent did.
INFRA = [
    (re.compile(r"预算已超限|insufficient_quota|余额不足"), "budget_exhausted"),
    (re.compile(r"status code: 429|请求频率过高|rate limit|too many requests", re.I), "rate_limited"),
    (re.compile(r"status code: 5\d\d|模型服务异常|overloaded|internal server error", re.I), "server_error"),
    (re.compile(r"connectex|actively refused|connection refused|no such host", re.I), "connect"),
    (re.compile(r"status code: 40[13]|unauthorized|invalid api key|secretary_token_missing", re.I), "auth"),
    (re.compile(r"timeout awaiting response headers|Client\.Timeout", re.I), "gateway_timeout"),
]


def read_json(path):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


def scan_events(path):
    """(tool calls, error of the last done event, step-limit notice seen). Whole-file byte scans: event files are
    megabytes of tiny lines and a per-line json.loads over ~400 of them is minutes."""
    try:
        with open(path, "rb") as f:
            data = f.read()
    except OSError:
        return 0, "", False
    calls = data.count(b'"type":"tool_call"')
    notice = "步数上限".encode("utf-8") in data
    error = ""
    i = data.rfind(b'"type":"done"')
    if i >= 0:
        start = data.rfind(b"\n", 0, i) + 1
        end = data.find(b"\n", i)
        try:
            obj = json.loads(data[start:end if end >= 0 else len(data)])
            p = obj.get("payload")
            if obj.get("type") == "done" and isinstance(p, dict) and p.get("error"):
                error = str(p["error"])
        except ValueError:
            pass
    return calls, error, notice


def err_tail(base):
    """Last meaningful line of the run's stderr (the sonic WARNING is on every run)."""
    try:
        with open(base + ".err", "rb") as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - 4096))
            text = f.read().decode("utf-8", errors="replace")
    except OSError:
        return ""
    lines = [x.strip() for x in text.splitlines() if x.strip() and not x.startswith("WARNING:")]
    return lines[-1][:300] if lines else ""


def agent_starts(base):
    """How many agent processes started in this run's data folder: more than one means two launches shared it."""
    try:
        with open(base + "_data" + os.sep + "agentgo.log", encoding="utf-8", errors="replace") as f:
            return sum(1 for line in f if "[agentgo] logging to" in line)
    except OSError:
        return None


def api_base(base):
    """Endpoint this run talked to (live_run.py writes it into the run's own config.json)."""
    cfg = read_json(os.path.join(base + "_data", "config.json")) or {}
    return str((cfg.get("llm") or {}).get("api_base", ""))


def arm_of(base):
    """(arm, library_sha) of the run. live_run.py writes <run>_arm.json when it installed a library; a bare run
    has neither file nor arm."""
    rec = read_json(base + "_arm.json") or {}
    return str(rec.get("arm") or ""), str(rec.get("library_sha") or "")


_EXE_SHA = {}


def exe_sha(path):
    """sha256 of the agentgo-cli.exe this round ran, or "" when the round's spec is unknown or the file is gone."""
    if not path:
        return ""
    if path not in _EXE_SHA:
        try:
            h = hashlib.sha256()
            with open(path, "rb") as f:
                for chunk in iter(lambda: f.read(1 << 20), b""):
                    h.update(chunk)
            _EXE_SHA[path] = h.hexdigest()
        except OSError:
            _EXE_SHA[path] = ""
    return _EXE_SHA[path]


def anchor_map():
    """{(legacy task, wall_clock_secs): (task_id, split)} from taskpacks/index.json (train anchors) and the vault
    manifest (heldout anchors). A heldout anchor's legacy name and budget live only in the vault, so without the
    vault those runs cannot be mapped -- by design."""
    out = {}
    for path, keys in ((os.path.join(riglib.repo_root(), "taskpacks", "index.json"), ("id", "split")),
                       (os.path.join(riglib.vault_root(), "vault-manifest.json"), ("id", "split"))):
        try:
            with open(path, encoding="utf-8") as f:
                for a in json.load(f)["anchors"]:
                    if "legacy" in a:
                        out[(a["legacy"], a["limits"]["wall_clock_secs"])] = (a["id"], a["split"])
        except (OSError, ValueError, KeyError):
            continue
    return out


# The same model is written two ways when summary.json is missing (the name is then read back from the run's file name).
MODEL_ALIAS = {"qwen_qwen3-7-max": "qwen/qwen3.7-max", "zhanlu_qwen3-7-max": "zhanlu/qwen3.7-max",
               "zhanlu_glm-5-2": "zhanlu/glm-5.2", "moma_kimi-k3": "moma/kimi-k3", "deepseek-v4-flash": "deepseek-v4-flash",
               "deepseek-v3-1": "deepseek-v3.1"}


def channel_of(model):
    """gateway = the zhanlu/moma proxy (native function calling); secretary = the local secretary API (an upstream
    that was first reached through a text protocol, see live-eval-coding section 27)."""
    return "gateway" if model.split("/")[0] in ("zhanlu", "moma") else "secretary"


def endpoint_of(rec):
    """Which upstream account a run actually used. The same model behind two tickets is two endpoints, and the
    pre-registration (2026-12-05) puts this in the cell key: c26 passed 5/6 on main and 2/6 on backup, so a cell that
    pools them is not one cell."""
    base = str(rec.get("api_base") or "")
    if "/a/" in base:
        return base.split("/a/")[-1].split("/")[0] or "?"
    return re.sub(r"^https?://", "", base).rstrip("/v1") or "?"


def parse_done(base):
    try:
        text = open(base + ".done", encoding="utf-8").read()
    except OSError:
        return None, None
    m = re.match(r"exit=(\S+) secs=(\d+)", text)
    if not m:
        return None, None
    ex = int(m.group(1)) if m.group(1).lstrip("-").isdigit() else m.group(1)
    return ex, int(m.group(2))


def scan_runs():
    """One record per c* run found under runs/r*/ (the earlier r1..r10 rounds are a different evaluation)."""
    recs = []
    rounds = riglib.batch_rounds(LIVE)
    amap = anchor_map()
    for rdir in sorted(glob.glob(os.path.join(RUNS, "r*")), key=lambda p: os.path.basename(p)):
        rname = os.path.basename(rdir)
        m = ROUND.match(rname)
        if not m or not os.path.isdir(rdir):
            continue
        summary = read_json(os.path.join(rdir, "summary.json")) or {}
        info = rounds.get(rname)
        limit = info["limit_secs"] if info else None
        cli = (info["cli"] or os.path.join(LIVE, "agentgo-cli.exe")) if info else ""
        for jl in sorted(glob.glob(os.path.join(rdir, "c*.jsonl"))):
            run = os.path.splitext(os.path.basename(jl))[0]
            tm = TASK.match(run)
            if not tm:
                continue
            base = os.path.join(rdir, run)
            ent = summary.get(run, {})
            ex, secs = ent.get("exit"), ent.get("secs")
            if ex is None:
                ex, secs = parse_done(base)
            _, model_slug, arm_tag = riglib.parse_tag(run)
            model = ent.get("model") or model_slug
            model = MODEL_ALIAS.get(model, model)
            arm, library_sha = arm_of(base)
            arm = arm or str(ent.get("arm") or arm_tag or "")
            task_id, split = amap.get((tm.group(1), limit), (None, None)) if limit is not None else (None, None)
            acc = read_json(base + "_accept.json")
            calls, done_error, notice = scan_events(jl)
            rec = {
                "round": rname, "round_no": int(m.group(1)), "run": run, "task": tm.group(1), "variant": tm.group(2),
                "model": model, "channel": channel_of(model), "api_base": api_base(base),
                "arm": arm, "library_sha": library_sha,
                "task_id": task_id, "split": split, "wall_clock_secs": limit, "exe_sha": exe_sha(cli),
                "exit": ex, "secs": secs, "judged": acc is not None,
                "accepted": bool(acc.get("accepted")) if acc is not None else None,
                "failed_checks": (acc or {}).get("failed", []), "recover_added": (acc or {}).get("recover_added", 0),
                "calls": calls, "step_limit_notice": notice, "done_error": done_error[:300], "err_tail": err_tail(base),
                "starts": agent_starts(base), "mtime": time.strftime("%Y-%m-%d %H:%M", time.localtime(os.path.getmtime(jl))),
            }
            rec["validity"], rec["reason"] = classify(rec)
            recs.append(rec)
    # k: which repeat this is inside one (task, build, library, model, arm, endpoint) -- the taskpack/1 primary key,
    # with the endpoint the 2026-12-05 registration added: two upstream accounts are not one cell.
    seen = Counter()
    for rec in sorted(recs, key=lambda r: (r["round_no"], r["run"])):
        key = (rec["task_id"] or rec["task"], rec["exe_sha"], rec["library_sha"], rec["model"],
               rec.get("arm", ""), endpoint_of(rec))
        seen[key] += 1
        rec["k"] = seen[key]
    return recs


def classify(rec):
    """-> (validity, reason). Only 'valid' runs are samples of the model on the task."""
    if rec["round"] in VOID_ROUNDS:
        return "excluded", "void_round:" + VOID_ROUNDS[rec["round"]][0]
    if not rec["judged"]:
        return "excluded", "unjudged"
    if rec["starts"] not in (None, 1):
        return "excluded", "shared_data"
    ex = rec["exit"]
    if ex is None:
        return "excluded", "incomplete"  # no .done and no summary entry: the run had not ended when the round was read
    if ex == 0:
        return "valid", "ended"
    if ex == "timeout":
        return "valid", "wall_clock_limit"  # the agent did not finish in time: a real failure, not an infrastructure error
    text = rec["done_error"] + " " + rec["err_tail"]
    for rx, name in INFRA:
        if rx.search(text):
            return "excluded", "infra:" + name
    return "excluded", "exit_nonzero_unclassified"


def signature(text):
    text = re.sub(r"\s+", " ", text).strip()
    return re.sub(r"\d+", "#", text)[:110]


def overview():
    recs = scan_runs()
    byr = defaultdict(list)
    for r in recs:
        byr[r["round"]].append(r)
    print(f"{'round':<5} {'n':>3} {'judged':>6} {'exit0':>5} {'timeout':>7} {'other':>5} {'acc':>4}  {'span':<24} providers / models")
    for rname in sorted(byr, key=lambda s: int(s[1:])):
        rs = byr[rname]
        ex0 = sum(1 for r in rs if r["exit"] == 0)
        to = sum(1 for r in rs if r["exit"] == "timeout")
        acc = sum(1 for r in rs if r["accepted"])
        ts = sorted(r["mtime"] for r in rs)
        models = sorted({r["model"] for r in rs})
        flag = "  VOID" if rname in VOID_ROUNDS else ""
        ports = sorted({re.sub(r"^https?://", "", r["api_base"]).rstrip("/v1") or "?" for r in rs})
        print(f"{rname:<5} {len(rs):>3} {sum(r['judged'] for r in rs):>6} {ex0:>5} {to:>7} {len(rs) - ex0 - to:>5} {acc:>4}  "
              f"{ts[0][5:]}..{ts[-1][11:]:<8} {', '.join(models)} @ {','.join(ports)}{flag}")
    print("\nnon-zero, non-timeout exits grouped by signature:")
    groups = defaultdict(list)
    for r in recs:
        if r["exit"] not in (0, "timeout"):
            groups[signature(r["done_error"] or r["err_tail"] or "(no text)")].append(r)
    for sig, rs in sorted(groups.items(), key=lambda kv: -len(kv[1])):
        rounds = sorted({r["round"] for r in rs}, key=lambda s: int(s[1:]))
        print(f"  {len(rs):>3} x [{rs[0]['validity']}/{rs[0]['reason']}] {sig}\n        rounds={','.join(rounds)} e.g. {rs[0]['run']}")
    print("\nruns that could not be classified (exit, secs, calls, stderr tail):")
    for r in recs:
        if r["reason"] in ("exit_nonzero_unclassified", "unjudged"):
            print(f"  {r['round']} {r['run']} [{r['reason']}] exit={r['exit']!r} secs={r['secs']} calls={r['calls']} err={r['err_tail'][:120]!r}")
    print("\nvalidity counts:", dict(Counter(f"{r['validity']}:{r['reason']}" for r in recs)))
    print("distinct models:", sorted({r["model"] for r in recs}))
    print("runs per starts-value (None = no agent log):", dict(Counter(r["starts"] for r in recs)))


def build():
    recs = scan_runs()
    os.makedirs(OUT, exist_ok=True)
    tmp = os.path.join(OUT, "ledger.jsonl.tmp")
    with open(tmp, "w", encoding="utf-8") as f:
        for r in recs:
            f.write(json.dumps(r, ensure_ascii=False) + "\n")
    os.replace(tmp, os.path.join(OUT, "ledger.jsonl"))
    print(f"wrote {len(recs)} runs to {os.path.join(OUT, 'ledger.jsonl')}")
    for k, v in sorted(Counter(f"{r['validity']}:{r['reason']}" for r in recs).items()):
        print(f"  {v:<36} {k}")


BAND = (0.2, 0.8)  # the pass@1 band a discriminating task must sit in (pre-registered; see docs/预登记-P0-2026-12-04.md)
CELL_MIN_N = 3     # a cell this small never counts toward any class
BAND_MIN_N = 6     # and an in-band label needs this many samples before it is trusted


def wilson(k, n, z=1.96):
    """Wilson 95% interval: stays honest at small n, where the normal approximation lies."""
    p = k / n
    d = 1 + z * z / n
    c = (p + z * z / (2 * n)) / d
    h = z * ((p * (1 - p) / n + z * z / (4 * n * n)) ** 0.5) / d
    return max(0.0, c - h), min(1.0, c + h)


def band_class(cells):
    """Class of one task from its (model -> (n, k)) cells.

    Two independent judgments the first version of this script confused. 'mixed' is a fact: some model both
    passes and fails the task, so the task is not saturated. 'in_band' is the goalpost: a cell big enough to
    trust (n >= BAND_MIN_N) has its point estimate inside the band. c1 wore the headroom label on a 1/7 cell
    whose point estimate sits below the band; c5 wore it on the pooled artifact of a pre-fix runtime defect.
    A mixed cell says "worth more samples"; only an in-band cell says "the ruler has a mid-difficulty task".
    """
    big = {m: nk for m, nk in cells.items() if nk[0] >= CELL_MIN_N}
    if not big:
        return "insufficient"
    if any(nk[0] >= BAND_MIN_N and BAND[0] <= nk[1] / nk[0] <= BAND[1] for nk in big.values()):
        return "in_band"
    if any(0 < nk[1] < nk[0] for nk in big.values()):
        return "mixed"
    if all(nk[1] == nk[0] for nk in big.values()):
        return "saturated"
    if all(nk[1] == 0 for nk in big.values()):
        return "floor"
    return "split"  # models differ, each is consistent: the task separates models but is not noisy for any of them


def headroom(min_round=0, by_task_id=False, by_channel=False):
    path = os.path.join(OUT, "ledger.jsonl")
    if not os.path.exists(path):
        print("run `build` first")
        return 1
    recs = [json.loads(line) for line in open(path, encoding="utf-8")]
    valid = [r for r in recs if r["validity"] == "valid" and r["round_no"] >= min_round]
    legend = {tid: (legacy, limit, split) for (legacy, limit), (tid, split) in anchor_map().items()}

    def key_of(r):
        return (r.get("task_id") or r["task"]) if by_task_id else r["task"]

    def chan_of(r):
        return endpoint_of(r) if by_channel else ""

    cells = defaultdict(lambda: [0, 0])
    for r in valid:
        c = cells[(key_of(r), r["model"], r.get("arm", ""), chan_of(r))]
        c[0] += 1
        c[1] += 1 if r["accepted"] else 0
    print(f"valid runs: {len(valid)} (rounds >= r{min_round}); excluded: "
          f"{dict(Counter(r['reason'] for r in recs if r['validity'] != 'valid' and r['round_no'] >= min_round))}")
    shas = defaultdict(set)
    for r in valid:
        if r.get("arm"):
            shas[r["arm"]].add(r.get("library_sha") or "?")
    for arm, seen in sorted(shas.items()):
        print(f"arm {arm}: library_sha {', '.join(sorted(s[:12] for s in seen))}"
              + ("  <-- ONE ARM NAME, SEVERAL LIBRARIES: these runs are not comparable" if len(seen) > 1 else ""))
    if by_task_id:
        unmapped = sum(1 for r in valid if not r.get("task_id"))
        print(f"cells keyed by taskpack anchor id; {unmapped} of {len(valid)} valid runs have no anchor "
              f"(their round's wall-clock budget was never recorded) and fall back to the legacy name")
    width = 16 if by_task_id else 5
    print(f"\n{'task':<{width}} {'arm':<6} {'endpoint':<8} {'model':<26} {'n':>3} {'pass':>4} {'pass@1':>7}  wilson 95%")
    for (task, model, arm, chan), (n, k) in sorted(
            cells.items(), key=lambda kv: (sort_key(kv[0][0], legend), kv[0][1], kv[0][2], kv[0][3])):
        lo, hi = wilson(k, n)
        print(f"{task[:width]:<{width}} {arm or '-':<6} {chan or '-':<8} {model:<26} {n:>3} {k:>4} {k / n:>7.2f}  "
              f"[{lo:.2f}, {hi:.2f}]")
    print(f"\n{'task':<{width}} {'arm':<6} {'endpoint':<8} {'class':<12} {'cells(n>=3)':>11} {'valid':>5} {'pooled':>8}  "
          f"per-model n/pass")
    anchors = sorted({(t, a, c) for t, _, a, c in cells}, key=lambda p: (sort_key(p[0], legend), p[1], p[2]))
    summary = {}
    for task, arm, chan in anchors:
        tc = {m: tuple(nk) for (t, m, a, c), nk in cells.items() if (t, a, c) == (task, arm, chan)}
        n = sum(nk[0] for nk in tc.values())
        k = sum(nk[1] for nk in tc.values())
        cls = band_class(tc)
        label = task[:16] + ("/" + arm if arm else "") + ("/" + chan if chan else "")
        legacy, limit, split = legend.get(task, ("", 0, ""))
        summary[label] = {
            "task": task, "legacy": legacy or None, "wall_clock_secs": limit or None, "split": split or None,
            "arm": arm, "endpoint": chan or None, "class": cls, "valid_runs": n,
            "pooled_pass": k / n if n else None,
            "cells": {m: {"n": nk[0], "k": nk[1], "pass": nk[1] / nk[0], "wilson95": list(wilson(nk[1], nk[0]))}
                      for m, nk in tc.items()},
        }
        per = " ".join(f"{m.split('/')[-1]}={nk[1]}/{nk[0]}" for m, nk in sorted(tc.items()))
        print(f"{task[:width]:<{width}} {arm or '-':<6} {chan or '-':<8} {cls:<12} "
              f"{sum(1 for nk in tc.values() if nk[0] >= CELL_MIN_N):>11} {n:>5} {k / n:>8.2f}  {per}")
    mixed = sum(1 for nk in cells.values() if nk[0] >= 2 and 0 < nk[1] < nk[0])
    multi = sum(1 for nk in cells.values() if nk[0] >= 2)
    print(f"\nnoise: {mixed} of {multi} (task, model, arm{', endpoint' if by_channel else ''}) cells with n>=2 "
          f"disagree with themselves (flip rate {mixed / multi if multi else float('nan'):.2f}); {len(anchors)} distinct "
          f"anchors (c5b etc. are the same task)")
    os.makedirs(OUT, exist_ok=True)
    suffix = ("_by_task_id" if by_task_id else "") + ("_by_channel" if by_channel else "")
    with open(os.path.join(OUT, f"headroom_from_r{min_round}{suffix}.json"), "w", encoding="utf-8") as f:
        json.dump({"min_round": min_round, "band": list(BAND), "band_min_n": BAND_MIN_N, "by_task_id": by_task_id,
                   "by_channel": by_channel, "tasks": summary,
                   "flip_rate": mixed / multi if multi else None}, f, ensure_ascii=False, indent=2)
    return 0


def sort_key(task, legend):
    """Order anchors by their legacy number, then by budget: an anchor id sorts where its legacy task sorts."""
    legacy, limit, _ = legend.get(task, (task, 0, ""))
    return (int(legacy[1:]) if re.fullmatch(r"c\d+", legacy) else 10 ** 6, limit)


def r0(min_round=0):
    """The same-arm flip rate the pre-registration asks for (R0, section 3), measured inside one
    (task_id, exe_sha, library_sha, model, arm, endpoint) group -- the only grouping under which two runs really are
    the same task, the same build, the same library and the same upstream account. A run with no anchor id or no
    recorded build is not R0 evidence: its budget or its build was never written down, so "same arm" cannot be checked.

    f is the registered estimator (2026-12-05): the share of same-arm pairs whose verdicts disagree."""
    path = os.path.join(OUT, "ledger.jsonl")
    if not os.path.exists(path):
        print("run `build` first")
        return 1
    recs = [json.loads(line) for line in open(path, encoding="utf-8")]
    valid = [r for r in recs if r["validity"] == "valid" and r["round_no"] >= min_round]
    legend = {tid: (legacy, limit, split) for (legacy, limit), (tid, split) in anchor_map().items()}
    groups = defaultdict(lambda: [0, 0])
    for r in valid:
        g = groups[(r.get("task_id") or "", r["exe_sha"], r["library_sha"], r["model"], r.get("arm", ""),
                    endpoint_of(r))]
        g[0] += 1
        g[1] += 1 if r["accepted"] else 0
    cells = defaultdict(lambda: [0, 0])  # in_band is a property of the anchor x model x endpoint cell, as registered
    for r in valid:
        c = cells[(r.get("task_id") or r["task"], r["model"], endpoint_of(r))]
        c[0] += 1
        c[1] += 1 if r["accepted"] else 0
    in_band = {key for key, (n, k) in cells.items() if n >= BAND_MIN_N and BAND[0] <= k / n <= BAND[1]}
    print(f"valid runs: {len(valid)} (rounds >= r{min_round})")
    print(f"{'anchor':<16} {'legacy':<7} {'limit':>5} {'exe':<12} {'lib':<12} {'model':<22} {'endpoint':<8} {'n':>3} "
          f"{'pass':>4} {'pairs':>6} {'discord':>7} {'f':>5}  in_band")
    pairs_all = disc_all = pairs_band = disc_band = skipped = 0
    for (tid, exe, lib, model, arm, chan), (n, k) in sorted(
            groups.items(), key=lambda kv: (sort_key(kv[0][0], legend), kv[0][3], kv[0][5])):
        if not tid or not exe:
            skipped += n
            continue
        if n < 2:
            continue
        pairs, disc = n * (n - 1) // 2, k * (n - k)
        legacy, limit, _ = legend.get(tid, ("?", 0, ""))
        band = (tid, model, chan) in in_band
        pairs_all += pairs
        disc_all += disc
        if band:
            pairs_band += pairs
            disc_band += disc
        print(f"{tid[:16]:<16} {legacy:<7} {limit:>5} {exe[:12]:<12} {(lib or '-')[:12]:<12} {model:<22} {chan:<8} "
              f"{n:>3} {k:>4} {pairs:>6} {disc:>7} {disc / pairs:>5.2f}  {'yes' if band else 'no'}")
    print(f"\n{skipped} runs left out: no anchor id or no recorded build, so 'same arm' cannot be checked")
    if pairs_all:
        print(f"all groups:     f = {disc_all / pairs_all:.3f} ({disc_all} discordant of {pairs_all} pairs)")
    else:
        print("no group with n>=2 and a known build")
    if pairs_band:
        print(f"in-band groups: f = {disc_band / pairs_band:.3f} ({disc_band} discordant of {pairs_band} pairs)")
        print("registration: f <= 0.15 on in-band anchors, and a paired reading needs d ~ 0.30 to see delta = 0.2")
    else:
        print("no in-band group with n>=2: R0 cannot be read")
    return 0


def main():
    sys.stdout.reconfigure(encoding="utf-8")
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    if cmd == "overview":
        overview()
        return 0
    if cmd == "build":
        build()
        return 0
    if cmd == "headroom":
        args = [a for a in sys.argv[2:] if not a.startswith("--")]
        return headroom(int(args[0]) if args else 0, "--task-id" in sys.argv[2:],
                        "--by-channel" in sys.argv[2:])
    if cmd == "r0":
        return r0(int(sys.argv[2]) if len(sys.argv) > 2 else 0)
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main())
