"""A scripted, OpenAI-compatible "model" for trying Mate's UI against the real engine without a real model.

Why: it makes a whole office turn reproducible and free: list the folder -> read the notes -> write a Word file
(asks you to approve) -> find deliver_file with tool_search -> deliver it -> answer. Streaming and tool calls go
through the same engine code as a real model, so tool cards, approvals, the artifacts panel, file changes and
history replay can be looked at (and screenshotted) without depending on a gateway.

Usage (from the repo root):

    python products/mate/devtools/fake_llm.py --prepare <dir>    # once: <dir>/config.json + a demo workspace
    python products/mate/devtools/fake_llm.py                    # keep running (port 18089)
    set MATE_DATA_DIR=<dir>
    mate-web.exe -no-browser                                     # or the desktop build

Pick the 整理会议纪要 case on the home screen, send it, approve the Word file when asked.
Only the standard library is used.
"""
import argparse
import json
import os
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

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

# What a model says when the engine offers it no tool that writes files (the read-only "计划" mode):
# it can only describe what it would do, and waits for a go-ahead.
PLAN_TEXT = (
    "我先只读了会议记录，还没有改动任何文件。打算这样做：\n\n"
    "1. 把内容整理成三段：会议结论、待办事项（负责人 + 截止时间）、需要关注的风险；\n"
    "2. 生成《会议纪要.docx》放进工作文件夹，并作为文件交付给你。\n\n"
    "你确认后我就开始。"
)
WRITERS = {"create_docx"}

SCRIPT = [
    ("list_workspace_dir", {"relative_path": "."}),
    ("code_view", {"file_path": "会议记录.txt"}),
    ("create_docx", {"relative_path": "会议纪要.docx", "title": "11 月例会纪要", "markdown": MINUTES_MD, "overwrite": True}),
    ("tool_search", {"query": "deliver_file"}),
    ("deliver_file", {"path": "会议纪要.docx", "title": "会议纪要"}),
]


def log(msg):
    with LOCK:
        with open(LOG, "a", encoding="utf-8") as f:
            f.write(time.strftime("%H:%M:%S ") + msg + "\n")


def tool_names(tools):
    return {t.get("function", {}).get("name", "") for t in tools}


# From a session's second turn on, the engine appends a user-role "run context" message (recalled memories) after the
# tool results of every round. It is not something the person said, so it must not restart the script.
HOST_CONTEXT = "运行上下文（宿主提供的参考数据"


def is_person(m):
    if m.get("role") != "user":
        return False
    c = m.get("content")
    text = c if isinstance(c, str) else "".join(p.get("text", "") for p in (c or []) if isinstance(p, dict))
    return not text.startswith(HOST_CONTEXT)


def plan_next(tools, n_tool):
    """('call', [call]) or ('text', str) for the n-th round after the last user message.

    A round whose tool is not offered ends the script with the final answer, so the log shows how far it got."""
    if n_tool < len(SCRIPT):
        name, args = SCRIPT[n_tool]
        if name in tool_names(tools):
            return "call", [{"name": name, "id": f"call_{n_tool}_{name}", "arguments": json.dumps(args, ensure_ascii=False)}]
        log(f"  !! tool {name} not offered at round {n_tool}")
        if name in WRITERS:
            return "text", PLAN_TEXT  # read-only mode: describe the plan instead of pretending to have done it
    return "text", FINAL_TEXT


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
        log(f"POST stream={stream} tools={len(tools)} n_tool={n_tool} writer_offered={bool(WRITERS & tool_names(tools))}")
        # The last few messages, so a run that does not advance can be explained from the log.
        tail = " | ".join(f"{m.get('role')}:{str(m.get('content') or m.get('tool_calls') or '')[:60]!r}" for m in messages[-5:])
        log(f"  tail: {tail}")
        # Requests without tools (titles, background upkeep) get a short plain answer.
        kind, payload = plan_next(tools, n_tool) if tools else ("text", "会议纪要整理")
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


def prepare(data_dir, port):
    """config.json pointing at this server + a demo workspace, in a data dir of your choice (not the real one)."""
    work = os.path.join(data_dir, "workspace")
    os.makedirs(work, exist_ok=True)
    with open(os.path.join(work, "会议记录.txt"), "w", encoding="utf-8") as f:
        f.write(NOTES)
    cfg = {
        "llm": {"api_base": f"http://127.0.0.1:{port}/v1", "api_key": "fake-key", "model": "fake-office"},
        "governance": {"control_mode": "balanced"},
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
    args = ap.parse_args()
    if args.prepare:
        return prepare(args.prepare, args.port)
    LOG = args.log
    open(LOG, "w", encoding="utf-8").close()
    print(f"scripted model on http://127.0.0.1:{args.port}/v1 (log: {LOG})", flush=True)
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
