"""Shared helpers for the live-eval rig: where the data lives, how a library is identified, how a run is named.

The identity functions follow docs/taskpack-v1.md §4: a tree is canonicalised by writing, for every file sorted by
its slash-separated relative path, the path, a NUL, an 8-byte little-endian length and the content. A library is the
editable surface (AGENTS.md + skills/<name>/SKILL.md) plus the dynamic tools the arm carries, so a library hash covers
both; two arms with the same bytes have the same hash no matter where they were built.
"""
import glob
import hashlib
import json
import os

DEFAULT_LIVE = r"E:\gosdk\tmp\live"

# The fields of tools.DynamicToolDef that decide what a tool does. created_at is deliberately absent: a tool
# re-created with the same body must hash the same.
TOOL_FIELDS = ("name", "description", "parameters", "code", "usage_guide", "env_vars")


def live_dir() -> str:
    return os.environ.get("AGENTGO_LIVE_DIR", DEFAULT_LIVE)


def repo_root() -> str:
    """The repository this file is checked out in (scripts/eval/live/riglib.py -> repo root)."""
    return os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))


def vault_root() -> str:
    """Where heldout anchors live: outside the repo and outside the live dir, so no LLM role can read them."""
    return os.environ.get("AGENTGO_TASKPACK_VAULT") or os.path.join(os.path.dirname(repo_root()), "taskpacks-vault")


def batch_rounds(live: str = "") -> dict:
    """{round: {"limit_secs", "cli", "spec", "tasks"}} for every round a batch spec launched.

    live_run.py takes both the agentgo-cli.exe and the wall-clock limit from the environment the spec sets, so a
    round's budget and build are knowable only from the spec that started it. A round no spec covers (r1-r33) is
    absent: its budget was never recorded, and its runs cannot be mapped to a taskpack anchor.
    """
    live = live or live_dir()
    out = {}
    for path in sorted(glob.glob(os.path.join(live, "batches", "*.json"))):
        try:
            with open(path, encoding="utf-8") as fh:
                spec = json.load(fh)
        except (OSError, ValueError):
            continue
        if "first_round" not in spec or "streams" not in spec:
            continue
        limit = int(spec.get("limit_secs", 600))
        cli = str((spec.get("env") or {}).get("AGENTGO_CLI", ""))
        tasks = list(spec.get("tasks", []))
        number = int(spec["first_round"])
        for _ in spec["streams"]:
            for _ in range(int(spec.get("repeats", 1))):
                out["r%d" % number] = {"limit_secs": limit, "cli": cli, "spec": os.path.basename(path), "tasks": tasks}
                number += 1
    return out


def canonical_tree(root: str) -> bytes:
    """Every file under root, sorted by relative path, as path + NUL + 8-byte LE length + content."""
    out = bytearray()
    for rel in sorted(_relpaths(root)):
        with open(os.path.join(root, rel.replace("/", os.sep)), "rb") as fh:
            body = fh.read()
        out += rel.encode("utf-8") + b"\x00" + len(body).to_bytes(8, "little") + body
    return bytes(out)


def _relpaths(root: str):
    if not os.path.isdir(root):
        return
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d != "__pycache__")
        for name in filenames:
            full = os.path.join(dirpath, name)
            yield os.path.relpath(full, root).replace(os.sep, "/")


def canonical_tools(rows) -> bytes:
    """The dynamic tool rows an arm carries, sorted by name, one length-prefixed field after another."""
    out = bytearray()
    for row in sorted(rows, key=lambda r: r.get("name", "")):
        for field in TOOL_FIELDS:
            value = row.get(field)
            if field == "env_vars" and value is not None and not isinstance(value, str):
                value = json.dumps(sorted(value), ensure_ascii=False)
            body = (value or "").encode("utf-8")
            out += field.encode("utf-8") + b"\x00" + len(body).to_bytes(8, "little") + body
        out += b"\x00"
    return bytes(out)


def library_sha(surface_root: str, tool_rows=()) -> str:
    """Identity of one arm: the editable surface tree plus the dynamic tools it carries."""
    h = hashlib.sha256()
    h.update(canonical_tree(surface_root))
    h.update(b"\x00")
    h.update(canonical_tools(tool_rows))
    return h.hexdigest()


def make_tag(stem: str, model: str, arm: str = "") -> str:
    """<task stem>__<model with / and . replaced>__<arm>; the arm segment is absent for an armless run."""
    tag = stem + "__" + model.replace("/", "_").replace(".", "-")
    return tag + "__" + arm if arm else tag


def parse_tag(run: str):
    """-> (stem, model_slug, arm). An armless run yields arm "".

    A model slug never contains a double underscore (models are written qwen/qwen3.7-max -> qwen_qwen3-7-max), so
    the last segment is the arm exactly when the name has three.
    """
    parts = run.split("__")
    if len(parts) >= 3:
        return "__".join(parts[:-2]), parts[-2], parts[-1]
    if len(parts) == 2:
        return parts[0], parts[1], ""
    return run, "", ""
