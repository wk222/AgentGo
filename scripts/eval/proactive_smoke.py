"""Black-box smoke test of the proactive loop through the real agentgo-cli binary.

Two OS processes share one data dir, exactly as the desktop app and the CLI do:
this script seeds the observation log (what the desktop would have written), then the CLI
scans and reports. With no --base it starts a local stub model that answers in the
evidence-citing format, so the whole path (CLI -> ChatOnce -> HTTP -> validator -> ledger ->
report -> budget file) is exercised with no tokens spent. With --base it talks to a real
OpenAI-compatible endpoint, which is how the model's own compliance gets checked.

    python proactive_smoke.py --cli E:\\gosdk\\tmp\\proactive-demo\\agentgo-cli.exe
    AGENTGO_TEST_KEY=... python proactive_smoke.py --cli ... --base http://127.0.0.1:18180/v1 --model qwen/qwen3.7-max

The key is read from the environment only and is never printed or written.
Exit code 0 = every check passed.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

STUB_ANSWER = {
    "candidates": [
        {"task": "改代码前先跑测试，写进工作约定", "evidence": ["E1", "E2"], "can": 0.9, "want": 0.7,
         "benefit_secs": 120, "interrupt": 1, "risk": "low", "reversible": True},
        {"task": "凭空的建议（引用不存在的事件）", "evidence": ["E999"], "can": 0.99, "want": 0.99,
         "benefit_secs": 3600, "interrupt": 1, "risk": "low", "reversible": True},
    ]
}


def start_stub(data_dir):
    """A local chat-completions endpoint. It saves the prompt it was shown for review."""
    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
            msgs = body.get("messages", [])
            with open(os.path.join(data_dir, "stub_prompt.txt"), "w", encoding="utf-8") as f:
                for m in msgs:
                    f.write(f"[{m.get('role')}]\n{m.get('content')}\n\n")
            out = {"id": "stub", "object": "chat.completion", "created": 1, "model": "stub",
                   "choices": [{"index": 0, "finish_reason": "stop",
                                "message": {"role": "assistant", "content": json.dumps(STUB_ANSWER, ensure_ascii=False)}}],
                   "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}
            raw = json.dumps(out).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def log_message(self, *a):
            pass

    srv = HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_port}/v1"


def seed(data_dir):
    """What the desktop app would have written: three sessions, steers and refusals."""
    now = int(time.time())
    rows = [
        ("seed-ask-1", -9000, "user_asked", "sA", "", "改一下登录页的样式"),
        ("seed-steer-1", -8800, "steer", "sA", "", "先跑测试再改代码"),
        ("seed-rej-1", -8700, "approval_rejected", "sA", "execute_bash", "先别删"),
        ("seed-ask-2", -6000, "user_asked", "sB", "", "把导出功能加上"),
        ("seed-steer-2", -5800, "steer", "sB", "", "不要直接改，先跑一遍测试"),
        ("seed-rej-2", -5700, "approval_rejected", "sB", "execute_bash", "先别删"),
        ("seed-steer-3", -3000, "steer", "sC", "", "改完要先把测试跑一遍"),
    ]
    os.makedirs(os.path.join(data_dir, "proactive"), exist_ok=True)
    with open(os.path.join(data_dir, "proactive", "observations.jsonl"), "w", encoding="utf-8") as f:
        for oid, dt, kind, sess, subj, text in rows:
            o = {"id": oid, "at": now + dt, "kind": kind, "session_id": sess, "text": text,
                 "detail": {"seeded": "smoke"}}
            if subj:
                o["subject"] = subj
            f.write(json.dumps(o, ensure_ascii=False) + "\n")
    return {r[0] for r in rows}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--cli", required=True)
    ap.add_argument("--data", default=r"E:\gosdk\tmp\proactive-demo\smoke-data")
    ap.add_argument("--base", default="")
    ap.add_argument("--model", default="stub")
    ap.add_argument("--show", action="store_true",
                    help="print the candidate ledger for a human to read (implied by --base)")
    a = ap.parse_args()

    shutil.rmtree(a.data, ignore_errors=True)
    os.makedirs(a.data, exist_ok=True)
    ids = seed(a.data)
    srv = None
    base = a.base
    if not base:
        srv, base = start_stub(a.data)
    key = os.environ.get("AGENTGO_TEST_KEY", "stub-key")
    json.dump({"llm": {"api_base": base, "model": a.model}}, open(os.path.join(a.data, "config.json"), "w"))

    env = dict(os.environ, XDG_DATA_HOME=a.data, AGENTGO_PROACTIVE="1", AGENTGO_PROACTIVE_LLM="1",
               AGENTGO_API_KEY=key)

    def cli(*args):
        p = subprocess.run([a.cli, "proactive", *args], env=env, capture_output=True, text=True,
                           encoding="utf-8", stdin=subprocess.DEVNULL, timeout=180)
        return p.returncode, p.stdout, p.stderr

    fails = []

    def check(ok, what):
        print(("PASS  " if ok else "FAIL  ") + what)
        if not ok:
            fails.append(what)

    rc, out, err = cli("--scan", "--json")
    scan_line = next((l for l in err.splitlines() if "扫描" in l), "")
    print("scan 1:", scan_line)
    check(rc == 0, "first --scan exits 0")
    report = json.loads(out)
    f = report["friction"]
    check(f["steers"] == 3 and f["approval_rejections"] == 2,
          f"a separate process sees the seeded corrections (steers={f['steers']}, rejections={f['approval_rejections']})")

    deliveries = []
    path = os.path.join(a.data, "proactive", "deliveries.jsonl")
    if os.path.exists(path):
        deliveries = [json.loads(l) for l in open(path, encoding="utf-8") if l.strip()]
    check(len(deliveries) >= 1, f"the ledger has {len(deliveries)} candidate(s)")
    check(all(d["stage"] == "record" for d in deliveries), "nothing was staged above 'record' (shadow mode)")
    check(all(d.get("evidence") for d in deliveries), "every candidate cites evidence")
    check(all(set(d["evidence"]) <= ids for d in deliveries), "every cited id is a real observation")
    check(all(d.get("action") for d in deliveries), "every candidate carries the judge's decision")
    check("E999" not in json.dumps(deliveries), "the candidate citing a non-existent event was dropped")
    model_cands = [d for d in deliveries if d["id"].startswith("c-") and "跑测试" in d["task"]]
    if not a.base:
        check(len(model_cands) >= 1, "the model's candidate reached the ledger")
        check("丢弃" in scan_line or "保留" in scan_line, "the scan reported what the validator did")

    rc, out, err = cli("--scan", "--json")
    scan2 = next((l for l in err.splitlines() if "扫描" in l), "")
    print("scan 2:", scan2)
    check("模型未调用" in scan2 and "per hour" in scan2, "a second scan in the hour does not call the model again")
    check(len([json.loads(l) for l in open(path, encoding="utf-8") if l.strip()]) == len(deliveries),
          "a second scan wrote nothing twice")
    check(os.path.exists(os.path.join(a.data, "proactive", "state.json")), "the model budget survived the process")

    rc, out, err = cli("--days", "7")
    for want in ("纠偏 5 次", "候选账本", "观察日志"):
        check(want in out, f"the text report shows {want!r}")

    if a.base or a.show:
        # A real model is stochastic, so its content is not asserted. What it proposed, and
        # what the validator kept, is for a person to read: did it cite E-aliases, are the
        # tasks about the seeded corrections, did it abstain where it should.
        print("\n候选账本（请人读；模型内容不做断言）：")
        for d in deliveries:
            print(f"  - [{d.get('action')}] {d['task']}\n"
                  f"      证据={d['evidence']}  can={d.get('can')} want={d.get('want')}"
                  f" 判决用 can={d.get('can_used')} want={d.get('want_used')}")

    if srv:
        srv.shutdown()
        print("\nprompt the model was shown:", os.path.join(a.data, "stub_prompt.txt"))
    print("\n" + ("ALL PASSED" if not fails else f"{len(fails)} FAILED"))
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
