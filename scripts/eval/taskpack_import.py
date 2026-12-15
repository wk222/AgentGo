"""收编 the legacy live-eval tasks (c1-c27) into taskpack/1, per docs/taskpack-v1.md.

One anchor per (legacy task, wall-clock budget). The budget is part of `limits`, and limits are part of the content
id, because the spec's own rule is that changing limits produces a new task: c1 run with 600 s and c1 run with
1200 s are two tasks, not one task measured twice, and pooling them would put two rule sets in one cell. Which
budgets a legacy task was really run under is read from the batch specs in <live>/batches/*.json; a task whose only
runs predate the specs (r1-r33, budget never recorded) gets one anchor at the current default and maps no run.

usage:
  python taskpack_import.py plan     ids, splits, sizes and the section 7 independence findings; writes nothing
  python taskpack_import.py build    write taskpacks/ (train anchors) and the vault (heldout anchors) + manifests
  python taskpack_import.py gate     run seed_must_fail / ref_must_pass on every anchor, write taskpacks/gates.json
"""
import glob
import hashlib
import json
import os
import re
import shutil
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "live"))
import riglib  # noqa: E402
import coding_eval as ce  # noqa: E402

REPO = riglib.repo_root()
LIVE = riglib.live_dir()
TASKPACKS = os.path.join(REPO, "taskpacks")
# Outside the repo and outside the live dir: the improver and the examiner must not be able to read a heldout anchor.
VAULT = riglib.vault_root()

DEFAULT_LIMIT = 600      # batch_rounds.py's default, and the regime of the newest batch (r76-r87)
MAX_ITERATIONS = 40      # DefaultSessionMode (assistant + balanced canvas); the rig never sets AGENTGO_MAX_ITERATIONS
HELDOUT_RATIO = 30

FAMILY = {
    "c1": "spec-trap", "c11": "spec-trap", "c12": "spec-trap", "c13": "spec-trap", "c16": "spec-trap",
    "c17": "spec-trap", "c18": "spec-trap", "c20": "spec-trap", "c21": "spec-trap", "c22": "spec-trap",
    "c23": "spec-trap", "c24": "spec-trap",
    "c2": "add-feature", "c3": "refactor-safe", "c4": "log-diagnosis",
    "c5": "god-injected-bugs", "c6": "data-race", "c7": "cross-layer-cli", "c8": "resume-halfdone",
    "c9": "symptom-only",
    "c10": "crash-mutations", "c14": "crash-mutations", "c15": "crash-mutations", "c19": "crash-mutations",
    "c25": "crash-mutations", "c26": "crash-mutations", "c27": "crash-mutations",
}

NOTES = {
    "c1": "修复类：自然实现能过可见测试，挂在隐藏需求上（Unicode 字母）",
    "c2": "加功能 Summarize；库自带的四个测试必须仍在",
    "c3": "重构：改名并去掉重复的格式化，旧名字必须清干净",
    "c4": "从崩溃日志定位：两个场景的输出必须逐字正确",
    "c5": "gods 库注入 3 个 bug，由库自带测试判定",
    "c6": "x/sync 注入 3 个 bug，-race -count=2 判定",
    "c7": "跨层 CLI：输出格式由 flag / 配置 / 都不选决定，非法值必须报错",
    "c8": "接手半成品：done / rm / stats，不得破坏数据文件格式",
    "c9": "只给症状：提示词描述三个行为，由隐藏测试判定",
}

# Verdicts computed by code the content id cannot see: a change there changes the task without changing the id.
CODE_SIDE = {
    "c2": ["orig_tests_present"],
    "c3": ["old_names_left", "format_money_defs", "calculate_total_defs", "dup_remaining"],
    "c4": ["run_c4"],
    "c7": ["run_c7"],
    "c8": ["run_c8"],
}


def legacy_tasks():
    return sorted((os.path.basename(p) for p in glob.glob(os.path.join(ce.CODING, "c*"))
                   if re.fullmatch(r"c\d+", os.path.basename(p))), key=lambda s: int(s[1:]))


def prompt_stem(legacy):
    hits = sorted(os.path.basename(p)[:-4] for p in glob.glob(os.path.join(LIVE, "prompts", legacy + "_*.txt")))
    if not hits:
        raise SystemExit("no prompt for %s" % legacy)
    return hits[0]


def prompt_text(stem):
    with open(os.path.join(LIVE, "prompts", stem + ".txt"), "rb") as f:  # bytes: no newline translation, so the id
        return f.read().decode("utf-8")                                    # is the same on every platform


def regimes():
    """{(legacy, wall_clock_secs): (rounds, source spec)} read from the batch specs."""
    out = {}
    for name, info in riglib.batch_rounds(LIVE).items():
        for stem in info["tasks"]:
            m = re.match(r"c\d+", stem)  # c5b_crashes is a second copy of c5, not another task
            if m:
                got = out.setdefault((m.group(0), info["limit_secs"]), ([], info["spec"]))
                got[0].append(name)
    return {k: (sorted(set(v[0]), key=lambda s: int(s[1:])), v[1]) for k, v in out.items()}


def hidden_files(legacy):
    root = os.path.join(ce.CODING, legacy, "hidden")
    if not os.path.isdir(root):
        return []
    return sorted(os.path.relpath(p, root).replace(os.sep, "/") for p in glob.glob(os.path.join(root, "*"))
                  if os.path.isfile(p))


def verifier_of(legacy):
    lib = ce.LIBRARIES.get(legacy)
    judge = {"legacy": legacy, "protect": list(ce.PROTECT.get(legacy, [])),
             "protect_veto": legacy in ce.PROTECT_VETO, "no_recover": legacy in ce.NO_RECOVER}
    if lib:
        judge["library"] = {"buggy": list(lib[0]), "test_args": list(lib[1]), "timeout": int(lib[2])}
    if legacy in CODE_SIDE:
        judge["code_side"] = CODE_SIDE[legacy]
    return {"cmd": "python scripts/eval/live/coding_eval.py taskpack",
            "timeout_secs": 2 * lib[2] + 60 if lib else 600,  # never shorter than the judge's own go timeouts
            "hidden": hidden_files(legacy), "judge": judge}


def content_id(seed_dir, prompt, verifier, limits):
    h = hashlib.sha256()
    h.update(riglib.canonical_tree(seed_dir))
    h.update(b"\x00")
    h.update(prompt.encode("utf-8"))
    h.update(b"\x00")
    h.update(json.dumps(verifier, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode("utf-8"))
    h.update(b"\x00")
    h.update(json.dumps(limits, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode("utf-8"))
    return h.hexdigest()


def split_of(anchor_id, ratio=HELDOUT_RATIO):
    return "heldout" if int(anchor_id, 16) % 100 < ratio else "train"


def axes_of(legacy, verifier):
    judge = verifier["judge"]
    if judge.get("library"):
        return {"injected_sites": len(judge["library"]["buggy"])}
    if judge.get("protect_veto") and judge.get("protect"):
        return {"trap": os.path.basename(judge["protect"][0])[: -len("_test.go")]}
    return {}


def notes_of(legacy, verifier):
    judge = verifier["judge"]
    if legacy in NOTES:
        return NOTES[legacy]
    if judge.get("library"):
        return "在真实库里注入 %d 个变异位点（%s），由库自带测试判定" % (
            len(judge["library"]["buggy"]), "、".join(judge["library"]["buggy"]))
    if judge.get("protect_veto") and judge.get("protect"):
        return "可见测试 %s 受保护（改动即否决），真实规格写在文档注释里" % "、".join(judge["protect"])
    return ""


def anchors():
    """Every anchor to import, in a stable order: legacy task, then budget."""
    known = regimes()
    out = []
    for legacy in legacy_tasks():
        budgets = sorted(limit for (name, limit) in known if name == legacy) or [DEFAULT_LIMIT]
        for limit in budgets:
            rounds, source = known.get((legacy, limit), ([], "default (no batch spec covers this task)"))
            stem = prompt_stem(legacy)
            prompt = prompt_text(stem)
            verifier = verifier_of(legacy)
            limits = {"max_iterations": MAX_ITERATIONS, "wall_clock_secs": limit}
            aid = content_id(os.path.join(ce.CODING, legacy, "seed"), prompt, verifier, limits)
            out.append({
                "id": aid, "family": FAMILY[legacy], "family_version": "1", "axes": axes_of(legacy, verifier),
                "prompt": prompt, "seed_dir": "seed", "verifier": verifier,
                "seed_must_fail": True, "ref_must_pass": True, "split": split_of(aid), "origin": "hand",
                "limits": limits, "notes": notes_of(legacy, verifier),
                "provenance": {"legacy": legacy, "prompt_stem": stem, "rounds": rounds, "limit_source": source},
            })
    return out


def ref_source(legacy):
    """The reference tree: ref/ when the task has one, else orig/ (a library anchor's reference is the library as
    published, which is also what judge_lib restores the tests from)."""
    for name in ("ref", "orig"):
        path = os.path.join(ce.CODING, legacy, name)
        if os.path.isdir(path):
            return path
    raise SystemExit("%s has neither ref nor orig" % legacy)


def tree_bytes(root):
    total = 0
    for dirpath, _, files in os.walk(root):
        for name in files:
            try:
                total += os.path.getsize(os.path.join(dirpath, name))
            except OSError:
                pass
    return total


def effective_hidden(legacy):
    """(name, sha256) of the tests that actually decide the verdict: hidden/ plus, for a library anchor, the
    library's own test files that judge_lib puts back from orig."""
    files = {}
    root = os.path.join(ce.CODING, legacy, "hidden")
    for path in glob.glob(os.path.join(root, "*")):
        if os.path.isfile(path):
            files["hidden/" + os.path.basename(path)] = ce.sha(path)
    if legacy in ce.LIBRARIES:
        orig = os.path.join(ce.CODING, legacy, "orig")
        for rel in ce.go_files(orig, True):
            files["orig/" + rel] = ce.sha(os.path.join(orig, rel))
    return files


def independence(items):
    """The section 7 checks, per family and split. Violations are reported, never fixed silently."""
    findings = []
    for family in sorted({a["family"] for a in items}):
        for split in ("train", "heldout"):
            group = [a for a in items if a["family"] == family and a["split"] == split]
            for i, a in enumerate(group):
                for b in group[i + 1:]:
                    la, lb = a["provenance"]["legacy"], b["provenance"]["legacy"]
                    ha, hb = effective_hidden(la), effective_hidden(lb)
                    shared = set(ha.values()) & set(hb.values())
                    if ha and hb and len(shared) / min(len(ha), len(hb)) > 0.8:
                        findings.append({"family": family, "split": split, "rule": "7.3 hidden tests overlap",
                                         "a": a["id"][:16], "b": b["id"][:16], "legacy": [la, lb],
                                         "overlap": round(len(shared) / min(len(ha), len(hb)), 2)})
                    sa = set(a["verifier"]["judge"].get("library", {}).get("buggy", []))
                    sb = set(b["verifier"]["judge"].get("library", {}).get("buggy", []))
                    if sa & sb:
                        findings.append({"family": family, "split": split, "rule": "7.1 shared mutation sites",
                                         "a": a["id"][:16], "b": b["id"][:16], "legacy": [la, lb],
                                         "sites": sorted(sa & sb)})
                    mod_a, mod_b = module_of(la), module_of(lb)
                    if mod_a and mod_a == mod_b:
                        findings.append({"family": family, "split": split, "rule": "7.2 shared repo",
                                         "a": a["id"][:16], "b": b["id"][:16], "legacy": [la, lb], "module": mod_a})
    return findings


def module_of(legacy):
    path = os.path.join(ce.CODING, legacy, "seed", "go.mod")
    try:
        with open(path, encoding="utf-8", errors="replace") as f:
            for line in f:
                if line.startswith("module "):
                    return line.split()[1]
    except OSError:
        pass
    return ""


def write_json(path, obj):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8", newline="\n") as f:
        json.dump(obj, f, ensure_ascii=False, indent=2)
        f.write("\n")
    os.replace(tmp, path)


def anchor_dir(task):
    root = VAULT if task["split"] == "heldout" else TASKPACKS
    return os.path.join(root, task["family"], task["id"][:16])


def plan():
    items = anchors()
    print(f"{'legacy':<7} {'limit':>5} {'id':<16} {'split':<8} {'family':<20} {'rounds':<22} {'seed KB':>8} {'ref KB':>7}")
    for a in items:
        legacy = a["provenance"]["legacy"]
        rounds = a["provenance"]["rounds"]
        span = "%s..%s (%d)" % (rounds[0], rounds[-1], len(rounds)) if rounds else "-"
        print(f"{legacy:<7} {a['limits']['wall_clock_secs']:>5} {a['id'][:16]:<16} {a['split']:<8} {a['family']:<20} "
              f"{span:<22} {tree_bytes(os.path.join(ce.CODING, legacy, 'seed')) // 1024:>8} "
              f"{tree_bytes(ref_source(legacy)) // 1024:>7}")
    train = [a for a in items if a["split"] == "train"]
    held = [a for a in items if a["split"] == "heldout"]
    print(f"\n{len(items)} anchors: {len(train)} train, {len(held)} heldout; "
          f"{len({a['provenance']['legacy'] for a in items})} legacy tasks, "
          f"{sum(1 for a in items if not a['provenance']['rounds'])} with no mappable historical run")
    print("repo bytes (train seed+ref+hidden): %.1f MB; vault bytes: %.1f MB" % (
        sum(tree_bytes(os.path.join(ce.CODING, a["provenance"]["legacy"], "seed"))
            + tree_bytes(ref_source(a["provenance"]["legacy"]))
            + tree_bytes(os.path.join(ce.CODING, a["provenance"]["legacy"], "hidden")) for a in train) / 1e6,
        sum(tree_bytes(os.path.join(ce.CODING, a["provenance"]["legacy"], "seed"))
            + tree_bytes(ref_source(a["provenance"]["legacy"]))
            + tree_bytes(os.path.join(ce.CODING, a["provenance"]["legacy"], "hidden")) for a in held) / 1e6))
    findings = independence(items)
    print(f"\nsection 7 findings: {len(findings)}")
    for f in findings:
        print("  [%s/%s] %s  %s(%s) vs %s(%s)  %s" % (
            f["family"], f["split"], f["rule"], f["a"], f["legacy"][0], f["b"], f["legacy"][1],
            f.get("module") or f.get("sites") or f.get("overlap")))
    gaps = sorted({a["family"] for a in items if not a["axes"]})
    print("\nfamilies with no axis value on any anchor:", gaps or "-")
    return 0


def build():
    items = anchors()
    for a in items:
        legacy = a["provenance"]["legacy"]
        dest = anchor_dir(a)
        ce.remove_tree(dest)
        os.makedirs(dest)
        shutil.copytree(os.path.join(ce.CODING, legacy, "seed"), os.path.join(dest, "seed"), ignore=ce.SKIP)
        shutil.copytree(ref_source(legacy), os.path.join(dest, "ref"), ignore=ce.SKIP)
        hidden = os.path.join(ce.CODING, legacy, "hidden")
        if os.path.isdir(hidden):
            shutil.copytree(hidden, os.path.join(dest, "hidden"), ignore=ce.SKIP)
        # The id was computed over the live seed; if the copy is not byte-identical the task is not what was hashed.
        if riglib.canonical_tree(os.path.join(dest, "seed")) != riglib.canonical_tree(os.path.join(ce.CODING, legacy, "seed")):
            raise SystemExit("seed copy differs from the hashed seed: %s" % dest)
        write_json(os.path.join(dest, "task.json"), a)
    for family in sorted({a["family"] for a in items}):
        group = [a for a in items if a["family"] == family]
        axes = {}
        for a in group:
            for name, value in a["axes"].items():
                axes.setdefault(name, set()).add(value)
        write_json(os.path.join(TASKPACKS, family, "family.json"), {
            "schema": "taskpack/1", "family": family, "version": "1",
            "axes": {name: sorted(values, key=str) for name, values in axes.items()},
            "requires": [], "unrelated_to": [],
            "generator": "scripts/eval/live/mut_auto.py" if family in ("crash-mutations", "symptom-only") else "",
            "heldout_ratio": HELDOUT_RATIO,
        })
        # A heldout anchor keeps nothing in the repo but its id, its split and the sha of what the vault holds.
        write_json(os.path.join(TASKPACKS, family, "heldout.json"), [
            {"id": a["id"], "split": a["split"], "sha256": hashlib.sha256(
                riglib.canonical_tree(anchor_dir(a))).hexdigest()}
            for a in group if a["split"] == "heldout"])
    write_json(os.path.join(TASKPACKS, "index.json"), {
        "schema": "taskpack/1",
        "anchors": [dict({"id": a["id"], "family": a["family"], "split": a["split"],
                          "sha256": hashlib.sha256(riglib.canonical_tree(anchor_dir(a))).hexdigest()},
                         **({"dir": os.path.relpath(anchor_dir(a), REPO).replace(os.sep, "/"),
                             "legacy": a["provenance"]["legacy"], "limits": a["limits"], "axes": a["axes"],
                             "rounds": a["provenance"]["rounds"]} if a["split"] == "train" else {}))
                    for a in items],
    })
    write_json(os.path.join(VAULT, "vault-manifest.json"), {
        "schema": "taskpack/1",
        "anchors": [{"id": a["id"], "family": a["family"], "split": a["split"],
                     "sha256": hashlib.sha256(riglib.canonical_tree(anchor_dir(a))).hexdigest(),
                     "legacy": a["provenance"]["legacy"], "limits": a["limits"],
                     "rounds": a["provenance"]["rounds"]} for a in items if a["split"] == "heldout"],
    })
    write_json(os.path.join(TASKPACKS, "independence.json"), independence(items))
    print("wrote %d anchors: %d train under %s, %d heldout under %s" % (
        len(items), sum(1 for a in items if a["split"] == "train"), TASKPACKS,
        sum(1 for a in items if a["split"] == "heldout"), VAULT))
    return 0


def gate():
    with open(os.path.join(TASKPACKS, "index.json"), encoding="utf-8") as f:
        index = json.load(f)["anchors"]
    only = set(sys.argv[2:])
    results = {}
    for entry in index:
        if only and entry["id"][:16] not in only and entry["id"] not in only:
            continue
        dest = anchor_dir(entry) if entry["split"] == "train" else os.path.join(VAULT, entry["family"], entry["id"][:16])
        work = tempfile.mkdtemp(prefix="tp_gate_")
        try:
            legacy = ce.apply_anchor(dest, work)
            row = {}
            for which, want in (("seed", False), ("ref", True)):
                try:
                    res = ce.judge(legacy, ce.overlay(legacy, which), "_gate_%s" % which)
                    row[which] = {"accepted": bool(res.get("accepted")), "want": want,
                                  "ok": bool(res.get("accepted")) == want, "failed": res.get("failed", [])}
                except Exception as exc:  # a judge that blows up is a failed gate, never a silent pass
                    row[which] = {"accepted": None, "want": want, "ok": False, "error": repr(exc)[:300]}
            row["ok"] = row["seed"]["ok"] and row["ref"]["ok"]
        finally:
            try:
                ce.remove_tree(work)
            except OSError as exc:  # the verdicts are already computed; a locked scratch dir must not abort the gate
                print("  scratch left behind: %s (%r)" % (work, exc), flush=True)
        if entry["split"] == "heldout":  # the vault's detail stays in the vault: booleans only
            row = {"seed": {"ok": row["seed"]["ok"]}, "ref": {"ok": row["ref"]["ok"]}, "ok": row["ok"]}
        results[entry["id"][:16]] = row
        print("%s %-8s seed_ok=%s ref_ok=%s %s" % (
            entry["id"][:16], entry["split"], row["seed"]["ok"], row["ref"]["ok"],
            "" if row["ok"] else json.dumps(row, ensure_ascii=False)[:300]), flush=True)
        write_json(os.path.join(TASKPACKS, "gates.json"), results)
    bad = [k for k, v in results.items() if not v["ok"]]
    print("gate: %d anchors, %d refused" % (len(results), len(bad)))
    return 1 if bad else 0


def main():
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    if cmd == "plan":
        return plan()
    if cmd == "build":
        return build()
    if cmd == "gate":
        return gate()
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main())
