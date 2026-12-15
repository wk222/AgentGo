"""Run the same creation task through the real agent loop on several models, concurrently.

Each run gets its own data folder, workspace and log files under $AGENTGO_LIVE_DIR/runs/<round>/<tag>.
The API key is read from the existing isolated config and handed to the child through the environment only.
Blocks until every run has ended (or hit the per-run limit) and writes summary.json. No polling needed.

An arm (AGENTGO_EVAL_ARM) makes the run carry a library instead of the bare agent: the library directory
(AGENTGO_EVAL_LIBRARY) holds the editable surface the runtime reads from its data dir -- AGENTS.md and
skills/<name>/SKILL.md -- plus an optional tools.json listing the dynamic tools to install. The arm's library
hash is written to <tag>_arm.json so the ledger can keep the arms apart. The empty library (A0) is a library
too: it still turns the skill middleware on, so two arms differ in the library and nothing else.

usage: python live_run.py <round> <model>|<prompt-file> [<model>|<prompt-file> ...]
"""
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import riglib  # noqa: E402

LIVE = riglib.live_dir()
CLI = os.environ.get("AGENTGO_CLI", os.path.join(LIVE, "agentgo-cli.exe"))  # a batch spec can point at another build
API_BASE = os.environ.get("AGENTGO_TEST_BASE", "http://127.0.0.1:18180/v1").rstrip("/")  # was :18080 until the proxy moved
LIMIT_SECS = int(os.environ.get("LIVE_LIMIT_SECS", 20 * 60))
ARM = os.environ.get("AGENTGO_EVAL_ARM", "").strip()
LIBRARY = os.environ.get("AGENTGO_EVAL_LIBRARY", "").strip()


def key() -> str:
    if os.environ.get("AGENTGO_TEST_KEY"):  # the local secretary endpoint has its own key; it is passed in the environment only
        return os.environ["AGENTGO_TEST_KEY"]
    cfg = json.load(open(os.path.join(LIVE, "data4", "config.json"), encoding="utf-8"))
    return cfg["llm"]["api_key"]


def install_library(data: str, library: str) -> dict:
    """Put the arm's editable surface and dynamic tools into this run's data dir.

    The runtime reads <dataDir>/AGENTS.md and <dataDir>/skills, and loads every dynamic_tools row at boot, so
    writing them here is what makes the arm differ from a bare run. tools.json is a list of DynamicToolDef
    objects (name, description, parameters, code, usage_guide, env_vars).
    """
    if not os.path.isdir(library):
        raise SystemExit("library %s is not a directory" % library)
    for name in ("AGENTS.md",):
        src = os.path.join(library, name)
        if os.path.isfile(src):
            shutil.copy2(src, os.path.join(data, name))
    skills = os.path.join(library, "skills")
    if os.path.isdir(skills):
        shutil.copytree(skills, os.path.join(data, "skills"), dirs_exist_ok=True)
    rows = []
    tools_json = os.path.join(library, "tools.json")
    if os.path.isfile(tools_json):
        rows = json.load(open(tools_json, encoding="utf-8"))
        if not isinstance(rows, list):
            raise SystemExit("%s must hold a list of tool definitions" % tools_json)
    if rows:
        # The same DDL tools.DynamicStore.migrate runs, so the CLI's CREATE TABLE IF NOT EXISTS is a no-op and its
        # ALTER TABLE ADD COLUMN env_vars has nothing to add.
        conn = sqlite3.connect(os.path.join(data, "agentgo.db"))
        try:
            conn.executescript(
                "CREATE TABLE IF NOT EXISTS dynamic_tools ("
                " name TEXT PRIMARY KEY, description TEXT NOT NULL, parameters TEXT, code TEXT,"
                " usage_guide TEXT, created_at INTEGER NOT NULL);"
                "ALTER TABLE dynamic_tools ADD COLUMN env_vars TEXT;"
            )
            now = int(time.time())
            for row in rows:
                values = []
                for field in riglib.TOOL_FIELDS:
                    value = row.get(field)
                    if field == "env_vars":
                        value = json.dumps(value or [], ensure_ascii=False)
                    elif value is not None and not isinstance(value, str):
                        value = json.dumps(value, ensure_ascii=False)
                    values.append(value)
                conn.execute(
                    "INSERT OR REPLACE INTO dynamic_tools"
                    " (name, description, parameters, code, usage_guide, env_vars, created_at)"
                    " VALUES (?,?,?,?,?,?,?)",
                    (values[0], values[1] or "", values[2], values[3], values[4], values[5], now),
                )
            conn.commit()
        finally:
            conn.close()
    return {"arm": ARM, "library_sha": riglib.library_sha(library, rows), "tools": [r.get("name") for r in rows]}


def run_one(round_dir: str, prompt: str, model: str, results: dict) -> None:
    stem = os.path.splitext(os.path.basename(prompt))[0]
    tag = riglib.make_tag(stem, model, ARM)
    base = os.path.join(round_dir, tag)
    data, ws = base + "_data", base + "_ws"
    for d in (data, ws):
        shutil.rmtree(d, ignore_errors=True)
        os.makedirs(d, exist_ok=True)
    # a task that starts from existing work names its folder in <prompt>.seed; it is copied into the workspace
    seed_file = os.path.splitext(prompt)[0] + ".seed"
    if os.path.exists(seed_file):
        seed = open(seed_file, encoding="utf-8").read().strip()
        shutil.copytree(seed, ws, dirs_exist_ok=True, ignore=shutil.ignore_patterns("__pycache__"))
    cfg = {
        "llm": {"api_base": API_BASE, "model": model},
        "governance": {"control_mode": "balanced"},
        "workspace": {"root": ws},
    }
    json.dump(cfg, open(os.path.join(data, "config.json"), "w", encoding="utf-8"), ensure_ascii=False, indent=2)

    env = dict(os.environ)
    # The agent runs -yolo, so it can read any absolute path. Handing it the rig's own location would hand it the
    # directory that holds every task's hidden/ and ref/; the vault path is the heldout answers. Neither is the
    # agent's business, whatever the parent shell happens to export.
    for name in ("AGENTGO_LIVE_DIR", "AGENTGO_TASKPACK_VAULT"):
        env.pop(name, None)
    env["XDG_DATA_HOME"] = data
    env["AGENTGO_API_KEY"] = key()
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    if ARM:
        if not LIBRARY:
            raise SystemExit("AGENTGO_EVAL_ARM=%s needs AGENTGO_EVAL_LIBRARY" % ARM)
        arm_record = install_library(data, LIBRARY)
        json.dump(arm_record, open(base + "_arm.json", "w", encoding="utf-8"), ensure_ascii=False, indent=2)
        # Without the middleware a SKILL.md never reaches the model, so an armed run that forgot it would measure
        # nothing. It is set for every arm, the empty one included, so the arms differ in the library alone.
        env["AGENTGO_EINO_SKILL_MW"] = "1"

    start = time.time()
    code = None
    with open(base + ".jsonl", "wb") as out, open(base + ".err", "wb") as err, open(prompt, "rb") as stdin:
        p = subprocess.Popen(
            [CLI, "run", "-yolo", "-json", "-w", ws],
            stdin=stdin, stdout=out, stderr=err, env=env, cwd=ws,
        )
        try:
            code = p.wait(timeout=LIMIT_SECS)
        except subprocess.TimeoutExpired:
            subprocess.run(["taskkill", "/T", "/F", "/PID", str(p.pid)], capture_output=True)
            code = "timeout"
    secs = int(time.time() - start)
    results[tag] = {"exit": code, "secs": secs, "model": model, "prompt": stem, "arm": ARM}
    tmp = base + ".done.tmp"
    open(tmp, "w", encoding="utf-8").write(f"exit={code} secs={secs}\n")
    os.replace(tmp, base + ".done")


def main() -> int:
    round_name, jobs = sys.argv[1], sys.argv[2:]
    round_dir = os.path.join(LIVE, "runs", round_name)
    # A round name is used once. Two launches into one round share data folders and workspaces and wreck each
    # other (it happened: r8), so the second launch stops here instead of running.
    try:
        os.makedirs(round_dir, exist_ok=False)
    except FileExistsError:
        print(f"round {round_name} already exists ({round_dir}); pick a new round name", file=sys.stderr)
        return 3
    results: dict = {}
    # each job is "<model>|<prompt-file>"
    threads = [threading.Thread(target=run_one, args=(round_dir, j.split("|", 1)[1], j.split("|", 1)[0], results)) for j in jobs]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    tmp = os.path.join(round_dir, "summary.json.tmp")
    json.dump(results, open(tmp, "w", encoding="utf-8"), indent=2)
    os.replace(tmp, os.path.join(round_dir, "summary.json"))
    print(json.dumps(results, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
