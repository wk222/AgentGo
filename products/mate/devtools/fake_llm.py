"""A scripted, OpenAI-compatible "model" for trying Mate's UI against the real engine without a real model.

Why: it makes a whole office turn reproducible and free: list the folder -> read the notes -> write a Word file
(asks you to approve) -> find deliver_file with tool_search -> deliver it -> answer. Streaming and tool calls go
through the same engine code as a real model, so tool cards, approvals, the artifacts panel, file changes and
history replay can be looked at (and screenshotted) without depending on a gateway.

In the read-only "计划" mode (the engine then offers submit_plan) it plays a planning turn instead: list the folder ->
read the notes -> ask_user (a question with choices) -> submit_plan (the plan card). The run pauses at both, like it
does for a real model. Approve the plan and it ends the turn with one line, and the next run is the office turn above;
answer the plan with something else and it hands over a second plan that carries those words.

Usage (from the repo root):

    python products/mate/devtools/fake_llm.py --prepare <dir>    # once: <dir>/config.json + a demo workspace
    python products/mate/devtools/fake_llm.py                    # keep running (port 18089)
    set MATE_DATA_DIR=<dir>
    mate-web.exe -no-browser                                     # or the desktop build

Pick the 整理会议纪要 case on the home screen, send it, approve the Word file when asked.

A message containing "预览样例" plays another turn (preview_samples.py): the engine writes a Word, an Excel and a
PowerPoint file and delivers them with a Markdown and a CSV file; "预览样例二" delivers five more (GBK text, HTML, JSON,
PNG, PDF) and "预览样例三" three that cannot be previewed (too large, no viewer, a broken Word file). They are for
trying the right panel's file preview. Prepare that data folder with `--mode open` so the
writes do not wait for approval.

A message containing "触发错误 401" (also 402, 404, 429, 500, 503, 断流, 乱码; add "仅工具" to let the plain-chat
fallback succeed, "仅一次" to fail only that turn) makes the model fail like a real gateway would (error_samples.py),
to see the error card.
Only the standard library is used.
"""
import argparse
import json
import os
import re
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import error_samples as es
import preview_samples as pv

PORT = 18089
LOCK = threading.Lock()
LOG = os.path.join(tempfile.gettempdir(), "mate-fake-llm.log")

NOTES = (
    "11 月例会记录\n"
    "时间：11 月 14 日 上午\n"
    "参会：张敏、李强、王芳\n"
    "1. 张敏汇报了 10 月销售数据，同比增长 12%，华东区域增速最快。\n"
    "2. 李强提出下月起试点新的审批流程，先在市场部和运营部运行两周。\n"
    "3. 王芳提醒试点部门排期紧，需要提前沟通，并请李强在 11 月 20 日前给出排期表。\n"
    "4. 决定：12 月第一周复盘试点结果。\n"
)

MINUTES_MD = """# 11 月例会纪要

时间：11 月 14 日 上午　参会：张敏、李强、王芳

## 一、会议结论
- 10 月销售同比增长 12%，华东区域增速最快。
- 下月起在市场部、运营部试点新的审批流程，先运行两周。
- 12 月第一周复盘试点结果。

## 二、待办事项
| 事项 | 负责人 | 截止时间 |
| --- | --- | --- |
| 给出试点排期表 | 李强 | 11 月 20 日 |
| 提前与试点部门沟通排期 | 王芳 | 试点启动前 |
| 复盘试点结果 | 全体 | 12 月第一周 |

## 三、风险
- 试点部门排期紧，若沟通不到位可能影响启动时间。
- 试点只覆盖两个部门，结论推广到全公司前需要再验证。
"""

FINAL_TEXT = (
    "会议纪要已整理完成，并已作为文件交付给你。\n\n"
    "**要点概览**\n"
    "- **会议结论**：10 月销售同比增长 12%；下月起在两个部门试点新审批流程；12 月第一周复盘。\n"
    "- **待办事项**：共 3 项，已写明负责人和截止时间，其中李强需在 11 月 20 日前给出排期表。\n"
    "- **风险**：试点部门排期紧，沟通不到位会影响启动。\n\n"
    "如果需要换成其他格式或补充议题背景，直接告诉我。"
)

# The read-only "计划" mode offers submit_plan. The scripted model then plays a planning turn: look at the folder and the
# notes, ask one question (the answer comes back as the tool's result), hand over a plan, and stop. The plan card in
# the conversation does the rest.
SUBMIT_PLAN = "submit_plan"
WRITERS = {"create_docx"}
PLAN_QUESTION = {
    "prompt": "纪要要整理成哪种格式？",
    "choices": json.dumps([{"id": "word", "label": "Word 文档"}, {"id": "md", "label": "Markdown 文本"}], ensure_ascii=False),
    "free_text": True,
}
PLAN_ARGS = {
    "title": "整理 11 月例会纪要",
    "plan": (
        "## 目标\n把会议记录整理成一份可以直接转发的 Word 纪要。\n\n"
        "## 步骤\n"
        "1. 读取《会议记录.txt》，提取会议结论、待办事项（负责人 + 截止时间）和风险；\n"
        "2. 生成《会议纪要.docx》，放进工作文件夹；\n"
        "3. 把文件交给你，并概述要点。\n\n"
        "## 会改动的内容\n- 新建 `会议纪要.docx`，不会改动原始记录。\n\n"
        "## 需要注意\n- 待办的截止时间只写会上明确提到的，没提到的标“待定”。"
    ),
    "files": ["会议记录.txt", "会议纪要.docx"],
}
PLAN_FINAL = "计划已交给你确认，通过后我再开始动手。"
PLAN_APPROVED = "收到，计划已批准。下一轮我会按计划开始动手。"


def plan_revised(feedback):
    """The second plan, after the person asked for a change: the same plan with their words worked in."""
    args = dict(PLAN_ARGS)
    args["title"] = PLAN_ARGS["title"] + "（已按意见调整）"
    args["plan"] = PLAN_ARGS["plan"] + "\n\n## 按你的意见调整\n" + (feedback or "（没有说明具体要改什么）")
    return args


SCRIPT = [
    ("list_workspace_dir", {"relative_path": "."}),
    ("code_view", {"file_path": "会议记录.txt"}),
    ("create_docx", {"relative_path": "会议纪要.docx", "title": "11 月例会纪要", "markdown": MINUTES_MD, "overwrite": True}),
    ("tool_search", {"query": "deliver_file"}),
    ("deliver_file", {"path": "会议纪要.docx", "title": "会议纪要"}),
]

# What the planning turn does before it hands the plan over. The plan itself (and a revised one) comes after.
PLAN_PREP = [
    ("list_workspace_dir", {"relative_path": "."}),
    ("code_view", {"file_path": "会议记录.txt"}),
    ("ask_user", PLAN_QUESTION),
]


def log(msg):
    with LOCK:
        with open(LOG, "a", encoding="utf-8") as f:
            f.write(time.strftime("%H:%M:%S ") + msg + "\n")


def tool_names(tools):
    return {t.get("function", {}).get("name", "") for t in tools}


last_tool_set = None


# From a session's second turn on, the engine appends a user-role "run context" message (recalled memories) after the
# tool results of every round. It is not something the person said, so it must not restart the script.
HOST_CONTEXT = "运行上下文（宿主提供的参考数据"


def is_person(m):
    if m.get("role") != "user":
        return False
    c = m.get("content")
    text = c if isinstance(c, str) else "".join(p.get("text", "") for p in (c or []) if isinstance(p, dict))
    return not text.startswith(HOST_CONTEXT)


def one_call(name, args, n):
    return "call", [{"name": name, "id": f"call_{n}_{name}", "arguments": json.dumps(args, ensure_ascii=False)}]


def run_state(messages, last_user):
    """What the current run has done so far: the tools it called, in order, and the newest tool result.

    A run that paused (ask_user, submit_plan) and was answered goes on with the same history, so this is also how the
    second half knows where the first half stopped."""
    called, result = [], ""
    for m in messages[last_user + 1:]:
        if m.get("role") == "assistant":
            called += [c.get("function", {}).get("name", "") for c in m.get("tool_calls") or []]
        elif m.get("role") == "tool":
            c = m.get("content")
            result = c if isinstance(c, str) else json.dumps(c, ensure_ascii=False)
    return called, result


def plan_turn(called, result):
    """The planning turn, worked out from what this run has done: prepare, ask, hand the plan over, then react to the answer."""
    if len(called) < len(PLAN_PREP):
        name, args = PLAN_PREP[len(called)]
        return one_call(name, args, len(called))
    if SUBMIT_PLAN not in called:
        return one_call(SUBMIT_PLAN, PLAN_ARGS, len(called))
    status, feedback = "", ""
    try:
        out = json.loads(result)
        status = out.get("status", "")
        m = re.search(r"wants this changed:\n(.*)\nRevise the plan", out.get("message", ""), re.S)
        feedback = m.group(1).strip() if m else ""
    except (ValueError, AttributeError):
        pass
    if status == "changes_requested" and called.count(SUBMIT_PLAN) < 2:
        return one_call(SUBMIT_PLAN, plan_revised(feedback), len(called))
    return "text", PLAN_APPROVED if status == "approved" else PLAN_FINAL


def plan_next(tools, messages, last_user):
    """('call', [call]) or ('text', str) for the next round of the current run.

    Which script plays depends on what the engine offers: submit_plan means the read-only plan mode. A round whose tool
    is not offered ends the script with the final answer, so the log shows how far it got."""
    called, result = run_state(messages, last_user)
    if SUBMIT_PLAN in tool_names(tools):
        return plan_turn(called, result)
    samples = pv.pick(pv.person_text(messages, last_user))
    if samples:
        script, closing = samples
        if len(called) < len(script):
            name, args = script[len(called)]
            if name in tool_names(tools):
                return one_call(name, args, len(called))
            log(f"  !! tool {name} not offered at round {len(called)}")
        return "text", closing
    n_tool = len(called)
    if n_tool < len(SCRIPT):
        name, args = SCRIPT[n_tool]
        if name in tool_names(tools):
            return one_call(name, args, n_tool)
        log(f"  !! tool {name} not offered at round {n_tool}")
    return "text", FINAL_TEXT


def log_history(messages):
    """The whole conversation the engine sent, one line per message: what the model really gets to see."""
    for i, m in enumerate(messages):
        c = m.get("content")
        text = c if isinstance(c, str) else json.dumps(c, ensure_ascii=False)
        calls = ",".join(tc.get("function", {}).get("name", "") for tc in m.get("tool_calls") or [])
        log(f"    [{i}] {m.get('role')}{' calls=' + calls if calls else ''}: {text[:300]!r}")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"  # the body ends when the connection closes: simplest valid SSE

    def log_message(self, fmt, *args):
        pass

    def _json(self, code, obj):
        raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _sse(self, obj):
        self.wfile.write(b"data: " + json.dumps(obj, ensure_ascii=False).encode("utf-8") + b"\n\n")
        self.wfile.flush()

    def do_GET(self):
        if self.path.rstrip("/").endswith("/models"):
            return self._json(200, {"object": "list", "data": [{"id": "fake-office", "object": "model"}]})
        self._json(404, {"error": "not found"})

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
        if not self.path.rstrip("/").endswith("/chat/completions"):
            return self._json(404, {"error": "unsupported path " + self.path})
        messages = body.get("messages") or []
        tools = body.get("tools") or []
        stream = bool(body.get("stream"))
        last_user = max([i for i, m in enumerate(messages) if is_person(m)] or [-1])
        n_tool = sum(1 for m in messages[last_user + 1:] if m.get("role") == "tool")
        log(f"POST stream={stream} tools={len(tools)} n_tool={n_tool} writer_offered={bool(WRITERS & tool_names(tools))} plan_offered={SUBMIT_PLAN in tool_names(tools)}")
        # The tools on offer, written whenever the set changes: what the engine really hands the model in a mode.
        global last_tool_set
        names = sorted(tool_names(tools))
        if names != last_tool_set:
            last_tool_set = names
            log(f"  tool set ({len(names)}): {', '.join(names)}")
        # The last few messages, so a run that does not advance can be explained from the log.
        tail = " | ".join(f"{m.get('role')}:{str(m.get('content') or m.get('tool_calls') or '')[:60]!r}" for m in messages[-5:])
        log(f"  tail: {tail}")
        if tools and n_tool == 0:
            log_history(messages)
        # "触发错误 401" and friends: fail this turn on purpose (error_samples.py).
        fail = es.pick(pv.person_text(messages, last_user), sum(1 for m in messages if is_person(m)), bool(tools))
        if fail:
            log(f"  !! failing on purpose: {fail}")
            return es.respond(self, fail)
        # Requests without tools (titles, background upkeep) get a short plain answer.
        kind, payload = plan_next(tools, messages, last_user) if tools else ("text", "会议纪要整理")
        created = int(time.time())

        def chunk(delta, finish=None):
            return {"id": "chatcmpl-fake", "object": "chat.completion.chunk", "created": created, "model": "fake-office",
                    "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}

        if not stream:
            msg = {"role": "assistant", "content": payload if kind == "text" else ""}
            if kind == "call":
                msg["tool_calls"] = [{"id": c["id"], "type": "function",
                                      "function": {"name": c["name"], "arguments": c["arguments"]}} for c in payload]
            return self._json(200, {"id": "chatcmpl-fake", "object": "chat.completion", "created": created, "model": "fake-office",
                                    "choices": [{"index": 0, "message": msg, "finish_reason": "tool_calls" if kind == "call" else "stop"}],
                                    "usage": {"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}})
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()
        self._sse(chunk({"role": "assistant", "content": ""}))
        time.sleep(0.4)
        if kind == "call":
            for i, c in enumerate(payload):
                self._sse(chunk({"tool_calls": [{"index": i, "id": c["id"], "type": "function",
                                                 "function": {"name": c["name"], "arguments": c["arguments"]}}]}))
            self._sse(chunk({}, "tool_calls"))
        else:
            for i in range(0, len(payload), 8):
                self._sse(chunk({"content": payload[i:i + 8]}))
                time.sleep(0.04)
            self._sse(chunk({}, "stop"))
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()


def prepare(data_dir, port, mode="balanced"):
    """config.json pointing at this server + a demo workspace, in a data dir of your choice (not the real one).

    The workspace is a sibling folder of the data dir, not inside it: the engine keeps the data dir closed to the
    agent (it holds the API key), so deliver_file refuses anything under it, as it should.
    """
    data_dir = os.path.abspath(data_dir)
    work = os.path.join(os.path.dirname(data_dir), os.path.basename(data_dir) + "-workspace")
    os.makedirs(data_dir, exist_ok=True)
    os.makedirs(work, exist_ok=True)
    with open(os.path.join(work, "会议记录.txt"), "w", encoding="utf-8") as f:
        f.write(NOTES)
    pv.write_assets(work)
    cfg = {
        "llm": {"api_base": f"http://127.0.0.1:{port}/v1", "api_key": "fake-key", "model": "fake-office"},
        "governance": {"control_mode": mode},
        "workspace": {"root": work},
    }
    with open(os.path.join(data_dir, "config.json"), "w", encoding="utf-8") as f:
        json.dump(cfg, f, ensure_ascii=False, indent=2)
    print(f"wrote {os.path.join(data_dir, 'config.json')} (workspace {work})")


def main():
    global LOG
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--port", type=int, default=PORT)
    ap.add_argument("--log", default=LOG, help="where each request is noted (default: system temp dir)")
    ap.add_argument("--prepare", metavar="DATA_DIR", help="write DATA_DIR/config.json and a demo workspace, then exit")
    ap.add_argument("--mode", default="balanced", choices=["strict", "balanced", "open"],
                    help="governance mode written by --prepare; open lets the engine write files without asking")
    args = ap.parse_args()
    if args.prepare:
        return prepare(args.prepare, args.port, args.mode)
    LOG = args.log
    open(LOG, "w", encoding="utf-8").close()
    print(f"scripted model on http://127.0.0.1:{args.port}/v1 (log: {LOG})", flush=True)
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
