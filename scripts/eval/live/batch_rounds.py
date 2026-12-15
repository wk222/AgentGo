# -*- coding: utf-8 -*-
"""Run a task set on several channels/models for N repeats, judge every run, write one summary.

The spec is a JSON file (batches\\<name>.json): the tasks, the number of repeats and, per channel, the base URL,
the NAME of the environment variable that holds its key (never the key itself) and the models. One stream per
channel runs its rounds one after another (a round starts all its jobs at once, as live_run.py does); streams run
side by side. An optional "arm" (with "library", the directory holding the editable surface it installs) makes every
run carry a library; a stream may override the spec's arm. An optional "env" object in the spec is added to the
environment of every run (AGENTGO_CLI picks
another agentgo-cli.exe). Nothing is printed while it runs. Progress goes to batches\\<name>\\PROGRESS.json, the result to
COMPLETED.md (or FAILED.md with the reason). Both are written atomically, so a watcher can wait on them.

usage: python batch_rounds.py <spec.json> [--check]      --check only runs the pre-flight tests
"""
import json
import os
import re
import subprocess
import sys
import threading
import time
import traceback
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import riglib  # noqa: E402

LIVE = riglib.live_dir()
HERE = os.path.dirname(os.path.abspath(__file__))  # the scripts run from wherever they are checked out
CLI = os.path.join(LIVE, "agentgo-cli.exe")
LOCAL = urllib.request.build_opener(urllib.request.ProxyHandler({}))  # these are local endpoints; no system proxy


def now() -> str:
    return time.strftime("%Y-%m-%d %H:%M:%S")


def atomic_write(path: str, text: str) -> None:
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        handle.write(text)
    os.replace(tmp, path)


def read_json(path: str):
    try:
        with open(path, encoding="utf-8") as handle:
            return json.load(handle)
    except (OSError, ValueError):
        return None


def tag_of(task: str, model: str, arm: str = "") -> str:
    return riglib.make_tag(task, model, arm)  # the same rule live_run.run_one names its files with


def arm_of(spec: dict, stream: dict):
    """-> (arm, library). A stream may override the spec's arm; an empty arm is a bare run."""
    arm = (stream.get("arm") or spec.get("arm") or "").strip()
    library = (stream.get("library") or spec.get("library") or "").strip()
    return arm, library


def plan(spec: dict) -> list:
    """[(stream, [round names])]: rounds are numbered consecutively, stream by stream."""
    number = int(spec["first_round"])
    streams = []
    for stream in spec["streams"]:
        rounds = []
        for _ in range(int(spec["repeats"])):
            rounds.append("r%d" % number)
            number += 1
        streams.append((stream, rounds))
    return streams


def preflight(spec: dict) -> list:
    """The reasons not to start (empty list = ready). Never prints or returns a key."""
    problems = []
    if not os.path.exists(CLI):
        problems.append("agentgo-cli.exe is missing")
    for task in spec["tasks"]:
        if not os.path.exists(os.path.join(LIVE, "prompts", task + ".txt")):
            problems.append("prompt missing: %s" % task)
    try:
        subprocess.run(["go", "version"], capture_output=True, check=True, timeout=30)
    except Exception as exc:  # the judge shells out to go
        problems.append("go is not usable: %s" % exc)
    for stream, rounds in plan(spec):
        label = stream["label"]
        for name in rounds:
            if os.path.exists(os.path.join(LIVE, "runs", name)):
                problems.append("round %s already exists" % name)
        arm, library = arm_of(spec, stream)
        if arm and not (library and os.path.isdir(library)):
            problems.append("%s: arm %s needs a library directory (got %r)" % (label, arm, library))
        key = os.environ.get(stream["key_env"]) if stream.get("key_env") else None
        if stream.get("key_env") and not key:
            problems.append("%s: environment variable %s is not set" % (label, stream["key_env"]))
        request = urllib.request.Request(stream["base"].rstrip("/") + "/models")
        if key:
            request.add_header("Authorization", "Bearer " + key)
        try:
            with LOCAL.open(request, timeout=15) as response:
                offered = {item.get("id") for item in json.load(response).get("data", [])}
        except Exception as exc:
            problems.append("%s: %s/models is not reachable: %s" % (label, stream["base"], exc))
            continue
        for model in stream["models"]:
            if model not in offered:
                problems.append("%s: model %s is not offered (offered: %s)" % (label, model, sorted(offered)))
    return problems


class Progress:
    def __init__(self, path: str, spec: dict):
        self.path = path
        self.lock = threading.Lock()
        self.data = {"spec": spec["name"], "started": now(), "phase": "running", "rounds": {}}
        self.flush()

    def flush(self) -> None:
        atomic_write(self.path, json.dumps(self.data, ensure_ascii=False, indent=2))

    def round(self, name: str, state: str, label: str) -> None:
        with self.lock:
            self.data["rounds"][name] = {"stream": label, "state": state, "at": now()}
            self.flush()

    def phase(self, value: str) -> None:
        with self.lock:
            self.data["phase"] = value
            self.data["at"] = now()
            self.flush()


def run_stream(spec: dict, stream: dict, rounds: list, out_dir: str, progress: Progress) -> None:
    env = dict(os.environ)
    env.update(spec.get("env") or {})
    env["AGENTGO_TEST_BASE"] = stream["base"]
    if stream.get("key_env"):
        env["AGENTGO_TEST_KEY"] = os.environ[stream["key_env"]]
    else:
        env.pop("AGENTGO_TEST_KEY", None)  # live_run.py then falls back to the key of its own isolated config
    env["LIVE_LIMIT_SECS"] = str(spec.get("limit_secs", 600))
    arm, library = arm_of(spec, stream)
    if arm:  # live_run.py installs the library and turns the skill middleware on for every arm, the empty one too
        env["AGENTGO_EVAL_ARM"] = arm
        env["AGENTGO_EVAL_LIBRARY"] = library
    else:
        env.pop("AGENTGO_EVAL_ARM", None)
        env.pop("AGENTGO_EVAL_LIBRARY", None)
    jobs = ["%s|%s" % (model, os.path.join(LIVE, "prompts", task + ".txt")) for model in stream["models"] for task in spec["tasks"]]
    for name in rounds:
        progress.round(name, "running", stream["label"])
        with open(os.path.join(out_dir, name + ".log"), "wb") as log:
            code = subprocess.run(
                [sys.executable, os.path.join(HERE, "live_run.py"), name] + jobs,
                env=env, stdout=log, stderr=subprocess.STDOUT,
            ).returncode
        progress.round(name, "done" if code == 0 else "failed(%s)" % code, stream["label"])


def judge_all(rounds: list, out_dir: str) -> None:
    for name in rounds:
        subprocess.run(
            [sys.executable, os.path.join(HERE, "coding_eval.py"), "judge", name],
            cwd=LIVE, capture_output=True, timeout=3600,
        )
    table = subprocess.run(
        [sys.executable, os.path.join(HERE, "coding_eval.py"), "table"] + rounds,
        cwd=LIVE, capture_output=True, text=True, encoding="utf-8", errors="replace",
    )
    atomic_write(os.path.join(out_dir, "table.txt"), table.stdout)


def collect(spec: dict, streams: list) -> list:
    rows = []
    for stream, rounds in streams:
        arm, _ = arm_of(spec, stream)
        for name in rounds:
            run_dir = os.path.join(LIVE, "runs", name)
            summary = read_json(os.path.join(run_dir, "summary.json")) or {}
            for model in stream["models"]:
                for task in spec["tasks"]:
                    tag = tag_of(task, model, arm)
                    info = summary.get(tag, {})
                    accept = read_json(os.path.join(run_dir, tag + "_accept.json"))
                    accepted, failed = None, []
                    if accept is not None:
                        accepted = accept.get("accepted")
                        failed = re.findall(r"--- FAIL: (\S+)", accept.get("test_output") or "")
                        if not accept.get("vet_ok", True):
                            failed.append("go vet")
                        if accept.get("protected_changed"):
                            failed.append("改了受保护文件")
                    rows.append({
                        "round": name, "label": stream["label"], "model": model, "task": task, "arm": arm,
                        "exit": info.get("exit", "?"), "secs": info.get("secs", "?"),
                        "accepted": accepted, "failed": failed,
                    })
    return rows


def matrix(spec: dict, streams: list, rows: list) -> list:
    cols = [(stream["label"], model, arm_of(spec, stream)[0]) for stream, _ in streams for model in stream["models"]]
    lines = ["| 任务 | " + " | ".join("%s · %s%s" % (label, model, "/" + arm if arm else "") for label, model, arm in cols) + " |",
             "|---|" + "---|" * len(cols)]
    totals = {col: [0, 0, 0] for col in cols}  # passed, judged, without a verdict

    def cell(passed: int, judged: int, missing: int, bold: bool = False) -> str:
        text = "%d/%d" % (passed, judged)
        text = "**%s**" % text if bold else text
        return text + ("（%d 次无判定）" % missing if missing else "")

    for task in spec["tasks"]:
        cells = []
        for col in cols:
            mine = [r for r in rows if r["task"] == task and (r["label"], r["model"], r["arm"]) == col]
            judged = [r for r in mine if r["accepted"] is not None]
            passed = [r for r in judged if r["accepted"]]
            missing = len(mine) - len(judged)
            totals[col][0] += len(passed)
            totals[col][1] += len(judged)
            totals[col][2] += missing
            cells.append(cell(len(passed), len(judged), missing))
        lines.append("| %s | %s |" % (task, " | ".join(cells)))
    lines.append("| **合计** | " + " | ".join(cell(*totals[col], bold=True) for col in cols) + " |")
    return lines


def details(rows: list) -> list:
    lines = ["| 轮 | 任务 | 渠道 · 模型 | 退出 | 秒 | 通过 | 失败的测试 |", "|---|---|---|---|---|---|---|"]
    for r in rows:
        verdict = "无判定" if r["accepted"] is None else ("是" if r["accepted"] else "否")
        lines.append("| %s | %s | %s · %s%s | %s | %s | %s | %s |" % (
            r["round"], r["task"], r["label"], r["model"], "/" + r["arm"] if r["arm"] else "",
            r["exit"], r["secs"], verdict, ", ".join(r["failed"]) or "-"))
    return lines


def render(spec: dict, streams: list, rows: list, started: str) -> str:
    exe_time = time.strftime("%m-%d %H:%M", time.localtime(os.path.getmtime(CLI)))
    out = ["# 批量结果：%s" % spec["name"], "", "## 目录", "", "1. [通过数 / 次数](#通过数--次数)", "2. [逐次明细](#逐次明细)", ""]
    out += ["说明：%s" % spec.get("note", ""), ""]
    out += ["开始 %s，结束 %s；每个任务每个模型重复 %s 次；判题 `coding_eval.py`；`%s` 构建于 %s。" % (
        started, now(), spec["repeats"], os.path.basename(CLI), exe_time), ""]
    out += ["轮次：" + "；".join("%s = %s" % (stream["label"], ", ".join(rounds)) for stream, rounds in streams), ""]
    out += ["## 通过数 / 次数", ""] + matrix(spec, streams, rows) + [""]
    out += ["## 逐次明细", ""] + details(rows) + [""]
    return "\n".join(out)


def main() -> int:
    global CLI
    spec = read_json(sys.argv[1])
    if spec is None:
        print("cannot read the spec: %s" % sys.argv[1])
        return 2
    CLI = (spec.get("env") or {}).get("AGENTGO_CLI", CLI)  # a spec can point at another build
    streams = plan(spec)
    problems = preflight(spec)
    if problems or "--check" in sys.argv[2:]:
        print("\n".join(problems) if problems else "pre-flight ok")
        print("agentgo-cli.exe built %s" % time.strftime("%m-%d %H:%M", time.localtime(os.path.getmtime(CLI))))
        for stream, rounds in streams:
            print("%s: %s x %d jobs per round" % (stream["label"], ",".join(rounds), len(stream["models"]) * len(spec["tasks"])))
        return 2 if problems else 0
    out_dir = os.path.join(LIVE, "batches", spec["name"])
    os.makedirs(out_dir, exist_ok=True)
    progress = Progress(os.path.join(out_dir, "PROGRESS.json"), spec)
    started = now()
    try:
        threads = [threading.Thread(target=run_stream, args=(spec, stream, rounds, out_dir, progress)) for stream, rounds in streams]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()
        progress.phase("judging")
        judge_all([name for _, rounds in streams for name in rounds], out_dir)
        rows = collect(spec, streams)
        atomic_write(os.path.join(out_dir, "COMPLETED.md"), render(spec, streams, rows, started))
        progress.phase("completed")
        return 0
    except Exception:
        atomic_write(os.path.join(out_dir, "FAILED.md"), "# 批量失败\n\n```\n%s```\n" % traceback.format_exc())
        progress.phase("failed")
        return 1


if __name__ == "__main__":
    sys.exit(main())
