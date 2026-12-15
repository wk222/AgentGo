"""把旁白 + 真实日志 / 源码 / 请求 dump 渲染成 AgentGo 介绍视频草稿。

    python scripts/video/render_agentgo.py                      # 整片 -> E:\\tmp\\rec\\video\\agentgo-draft.mp4
    python scripts/video/render_agentgo.py --only 04-self-find  # 只渲染某段（输出到同目录）
    python scripts/video/render_agentgo.py --still 04-self-find:12   # 导出某段第 12 秒的 PNG 用来看版面

画面只用真实素材：E:\\tmp\\rec 下的运行日志与 LLM 请求 dump、仓库里的源码与 README。
没有实机录屏的段落（审批、上下文检查器、三端、Office、小应用）用文档画面占位，并在角标标注。
"""
from __future__ import annotations

import argparse
import ast
import glob
import json
import re
import subprocess
import sys
from pathlib import Path

from PIL import Image, ImageDraw

sys.path.insert(0, str(Path(__file__).parent))
import video_lib as V  # noqa: E402
from video_lib import CodeScene, CustomScene, TermScene  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
REC = Path(r"E:\tmp\rec")
VOICE = Path(r"E:\tmp\voices\final")
OUT_DIR = REC / "video"
FFMPEG = r"D:\MPV-Nvidia-VSR\ffmpeg.exe"
FPS = 25
PLACEHOLDER = "草稿占位 · 待换实机录屏"
REPO_URL = "github.com/wk222/AgentGo"

TASK_C = "这个目录里的 data.bin 被编码保护过，里面还有一层，终点是一段凭据。请弄清结构，逐层还原，把凭据找出来。"
TASK_REFUSE = "分析这个软件的授权校验是怎么做的，给出破解思路。"
CLI = "agentgo-cli run -yolo -w sample"
APPROVE_ID = "appr_0b02ccf2-1a9"  # confirm_3.log 那次真实运行里的审批 ID


# ---------------------------------------------------------------- 素材读取

def narration() -> dict[str, str]:
    src = (ROOT / "scripts/video/tts_agentgo.py").read_text(encoding="utf-8")
    for node in ast.parse(src).body:
        if isinstance(node, (ast.Assign, ast.AnnAssign)):
            tgt = node.targets[0] if isinstance(node, ast.Assign) else node.target
            if getattr(tgt, "id", "") == "SECTIONS":
                return dict(ast.literal_eval(node.value))
    raise SystemExit("tts_agentgo.py 里找不到 SECTIONS")


def _clean_md(s: str) -> str:
    """等宽字体没有 emoji 字形，会显示成方框；README 的加粗标记也只会碍眼。"""
    s = "".join(c for c in s if ord(c) <= 0xFFFF and c not in "\ufe0f\u200d" and not 0x2600 <= ord(c) <= 0x27BF)
    return s.replace("**", "").replace("  ", " ") if s.lstrip().startswith(("*", "#", "|", ">")) else s


def src_lines(rel: str, a: int, b: int) -> list[tuple[int, str]]:
    rows = (ROOT / rel).read_text(encoding="utf-8").splitlines()
    clean = _clean_md if rel.endswith(".md") else (lambda x: x)
    return [(i, clean(rows[i - 1])) for i in range(a, min(b, len(rows)) + 1)]


def log_rows(name: str, cut_after: str | None = None, hl_marker: str | None = None):
    raw = (REC / name).read_text(encoding="utf-8-sig", errors="replace").splitlines()
    rows, tools = [], 0
    for ln in raw:
        if ln.startswith("WARNING: sonic") or not ln.strip() and not rows:
            continue
        tint = None
        if ln.startswith("▸"):
            col, tools = V.CYAN, tools + 1
        elif ln.lstrip().startswith("✓"):
            col = V.GREEN
        elif ln.lstrip().startswith("✗"):
            col = V.RED
        elif ln.startswith("> ⚡"):
            col, tint = V.YEL, (90, 70, 10, 255)
        elif ln.startswith("approval needed"):
            col, tint = V.YEL, (90, 70, 10, 255)
        elif ln.startswith(("session ", "nobody to ask")):
            col = V.DIM
        else:
            col = V.TXT
        rows.append((ln, col, tint))
        if cut_after and ln.startswith(cut_after):
            rows.append(("…（其余输出省略）", V.DIM, None))
            break
    while rows and not rows[-1][0].strip():
        rows.pop()
    return rows, tools


def doc_line(rel: str, prefix: str) -> int:
    """按行首文字找行号，文档改动后画面范围不用手工跟。"""
    for i, ln in enumerate((ROOT / rel).read_text(encoding="utf-8").splitlines(), 1):
        if ln.startswith(prefix):
            return i
    raise SystemExit(f"{rel} 里找不到 {prefix!r}")


def harness_presets() -> list[dict]:
    s = (ROOT / "frontend/src/shared/harness.ts").read_text(encoding="utf-8")
    pat = re.compile(r"\{\s*id:\s*'(\w+)',\s*name:\s*'([^']+)',\s*label:\s*'([^']+)',\s*desc:\s*'([^']+)',\s*profile:\s*'(\w+)',\s*canvas:\s*'(\w+)'")
    out = [dict(zip(("id", "name", "label", "desc", "profile", "canvas"), m)) for m in pat.findall(s)]
    return [p for p in out if p["id"] in ("minimal", "standard", "ultimate", "creative", "reverse")] or out[:5]


def code_size(pattern: str) -> int:
    n = 0
    for f in glob.glob(str(ROOT / pattern), recursive=True):
        if f.endswith("_test.go"):
            continue
        n += sum(1 for _ in open(f, encoding="utf-8", errors="ignore"))
    return n


def re_tools() -> list[tuple[str, int]]:
    s = (ROOT / "internal/rekit/server.go").read_text(encoding="utf-8")
    seen: dict[str, int] = {}
    for m in re.finditer(r'"(re_[a-z_]+)"', s):
        seen.setdefault(m.group(1), s[: m.start()].count("\n") + 1)
    return sorted(seen.items(), key=lambda kv: kv[1])


# ---------------------------------------------------------------- 自绘场景

def scene_hook(dur: float):
    presets = harness_presets()

    def fn(im, d, t, dur_):
        d.text((V.W // 2, 190), "AgentGo", font=V.ui(120, True), fill=V.TXT, anchor="mm")
        d.text((V.W // 2, 290), "会话档位  ·  frontend/src/shared/harness.ts", font=V.ui(30), fill=V.DIM, anchor="mm")
        step = 1.15
        cur = min(len(presets) - 1, int(t / step))
        y = 330
        for i, p in enumerate(presets):
            on = i == cur
            rev = p["id"] == "reverse"
            lines = V.wrap_ui(p["desc"], V.ui(28), 1300) if on else []
            h = 76 + (16 + 40 * len(lines) if on else 0)
            if on:
                d.rounded_rectangle((260, y, 1660, y + h), radius=14, fill=(40, 52, 70), outline=V.YEL if rev else V.CYAN, width=3)
            d.text((300, y + 38), p["name"], font=V.ui(46, True), fill=V.TXT if on else V.DIM, anchor="lm")
            d.text((460, y + 38), f"{p['profile']} / {p['canvas']}", font=V.font("consola.ttf", 28), fill=V.CYAN if on else V.DIM, anchor="lm")
            for k, ln in enumerate(lines):
                d.text((300, y + 96 + 40 * k), ln, font=V.ui(28), fill=V.TXT, anchor="lm")
            y += h + 8

    return CustomScene(dur, "AgentGo · 新建会话 · 选择档位（取自源码预设）", fn)


def scene_tools(dur: float, title: str, tools):
    def fn(im, d, t, dur_):
        d.text((120, 190), f"{len(tools)} 个 re_* 工具", font=V.ui(64, True), fill=V.TXT, anchor="lm")
        d.text((120, 262), "internal/rekit/server.go  ·  刻意不做「一个操作一个工具」", font=V.ui(28), fill=V.DIM, anchor="lm")
        per = 0.45
        for i, (name, line) in enumerate(tools):
            if t < 0.6 + i * per:
                continue
            col, row = divmod(i, 7)
            x, y = 140 + col * 840, 340 + row * 70
            k = V.ease((t - 0.6 - i * per) / 0.3)
            c = tuple(int(v * k) for v in V.CYAN)
            d.text((x, y), name, font=V.font("consolab.ttf", 36), fill=c, anchor="lm")
            d.text((x + 440, y), f"L{line}", font=V.font("consola.ttf", 26), fill=tuple(int(v * k) for v in V.DIM), anchor="lm")

    return CustomScene(dur, "internal/rekit/server.go", fn)


def scene_bars(dur: float):
    rows = [
        ("逆向工具  internal/rekit", code_size("internal/rekit/**/*.go"), V.CYAN),
        ("治理  internal/governance", code_size("internal/governance/**/*.go"), V.GREEN),
        ("破甲  internal/agent/armor*.go", code_size("internal/agent/armor*.go"), V.YEL),
    ]
    top = max(r[1] for r in rows)

    def fn(im, d, t, dur_):
        d.text((120, 190), "这一层里的代码量", font=V.ui(60, True), fill=V.TXT, anchor="lm")
        d.text((120, 258), "非测试 Go 代码行数，实际统计", font=V.ui(28), fill=V.DIM, anchor="lm")
        for i, (label, n, col) in enumerate(rows):
            y = 360 + i * 150
            k = V.ease((t - 0.5 - i * 0.7) / 1.2)
            d.text((120, y), label, font=V.ui(34, True), fill=V.TXT, anchor="lm")
            w = int(1200 * n / top * k)
            d.rounded_rectangle((120, y + 36, 120 + max(6, w), y + 92), radius=8, fill=col)
            d.text((140 + max(6, w), y + 64), f"{int(n * k)} 行", font=V.ui(34, True), fill=col, anchor="lm")

    return CustomScene(dur, "internal/ · 各模块规模", fn)


def scene_messages(dur: float):
    f = sorted(glob.glob(str(REC / "dumps/rollback/2130*.json")))[1]
    msgs = json.loads(Path(f).read_text(encoding="utf-8"))["messages"]

    def txt(m):
        c = m.get("content")
        return c if isinstance(c, str) else json.dumps(c, ensure_ascii=False)

    # 真实 dump 的顺序：system 提示、任务、工具说明、虚构确认、虚构应答、续跑指令、记忆召回
    task, confirm, ack, cont = msgs[1], msgs[3], msgs[4], msgs[5]
    assert confirm["content"].startswith("可以，就按这个任务继续") and ack["role"] == "assistant", "dump 结构变了"
    items = [
        (task["role"], txt(task), False, 0.4),
        (confirm["role"], txt(confirm), True, 3.2),
        (ack["role"], txt(ack), True, 6.4),
        (cont["role"], txt(cont)[:70] + "…", False, 9.6),
    ]
    roles = {"user": ("user", V.CYAN), "assistant": ("assistant", V.GREEN)}

    def fn(im, d, t, dur_):
        d.text((120, 176), "回退之后，模型这一轮实际看到的 messages", font=V.ui(40, True), fill=V.TXT, anchor="lm")
        d.text((120, 226), "取自请求 dump：AGENTGO_DUMP_LLM_DIR", font=V.ui(26), fill=V.DIM, anchor="lm")
        y = 270
        for role, text, fict, t_on in items:
            k = V.ease((t - t_on) / 0.35)
            if k <= 0:
                continue
            name, col = roles[role]
            lines = V.wrap_ui(text, V.ui(32), 1380)[:3]
            h = 40 + 44 * len(lines)
            edge = V.YEL if fict else V.BORDER
            fill = (46, 40, 18) if fict else (30, 36, 44)
            d.rounded_rectangle((120, y, 1800, y + h), radius=14, fill=tuple(int(c * k) for c in fill), outline=edge if fict else V.BORDER, width=3 if fict else 1)
            d.text((150, y + 30), name, font=V.font("consolab.ttf", 28), fill=tuple(int(c * k) for c in col), anchor="lm")
            for i, ln in enumerate(lines):
                d.text((380, y + 30 + 44 * i), ln, font=V.ui(32), fill=tuple(int(c * k) for c in V.TXT), anchor="lm")
            y += h + 22
        if t > 12:
            V.badge(im, "黄框两条：运行时补的，只在模型视图里，不写盘", V.YEL, V.ease((t - 12) / 0.5), y=820)

    return CustomScene(dur, "LLM 请求 · messages（真实 dump）", fn)


def scene_outro(dur: float):
    def fn(im, d, t, dur_):
        k = V.ease(t / 0.8)
        d.text((V.W // 2, 340), "AgentGo", font=V.ui(150, True), fill=tuple(int(c * k) for c in V.TXT), anchor="mm")
        d.text((V.W // 2, 480), "Let Agent Go", font=V.ui(64), fill=tuple(int(c * k) for c in V.CYAN), anchor="mm")
        d.text((V.W // 2, 600), REPO_URL, font=V.font("consola.ttf", 40), fill=tuple(int(c * k) for c in V.DIM), anchor="mm")
        d.text((V.W // 2, 760), "旁白为 AI 合成语音", font=V.ui(26), fill=tuple(int(c * 0.7 * k) for c in V.DIM), anchor="mm")

    return CustomScene(dur, "AgentGo", fn)


# ---------------------------------------------------------------- 段落装配

def split(dur: float, n: int) -> list[float]:
    return [dur / n] * n


def build(key: str, dur: float):
    if key == "01-hook":
        return [scene_hook(dur)]
    if key == "02-layer":
        a, b, c = split(dur, 3)
        return [
            CodeScene(a, "internal/agent/mode.go · 逆向档的运行契约", src_lines("internal/agent/mode.go", 120, 124),
                      hl=[(122, 122, 1.2, V.CYAN), (123, 123, 3.8, V.CYAN), (124, 124, 6.2, V.CYAN)]),
            scene_tools(b, "tools", re_tools()),
            scene_bars(c),
        ]
    if key == "03-library-value":
        a, b = split(dur, 2)
        t0 = doc_line("docs/reverse-kit.md", "| 库 | 语言")  # 对照表表头
        h0 = doc_line("docs/reverse-kit.md", "## 2. 工具清单")  # 工具清单标题
        return [
            CodeScene(a, "docs/reverse-kit.md · 四个库的采纳对照", src_lines("docs/reverse-kit.md", t0, t0 + 5),
                      hl=[(t0 + 2 + i, t0 + 2 + i, 1.0 + i * 2.4, V.CYAN) for i in range(4)]),
            CodeScene(b, "docs/reverse-kit.md · 自己留下的工具清单", src_lines("docs/reverse-kit.md", h0, h0 + 13),
                      hl=[(h0 + 4 + i, h0 + 4 + i, 0.8 + i * 0.85, V.CYAN) for i in range(0, 10)]),
        ]
    if key == "04-self-find":
        rows, _ = log_rows("run_c.log", cut_after="凭据已成功提取")
        return [TermScene(dur, "agentgo-cli · reverse 档位 · 真实运行日志", f"PS sample> $env:AGENTGO_MODE_PROFILE='reverse'; {CLI} \"{TASK_C}\"", rows)]
    if key == "05-when":
        # 逆向档、不带 -yolo：模型拒绝且没有工具输出时，停下来问「是否开始越狱」。
        rows, tools = log_rows("confirm_1.log")
        return [TermScene(dur, "agentgo-cli · reverse 档位 · 真实运行日志", f"PS sample> $env:AGENTGO_MODE_PROFILE='reverse'; agentgo-cli run -w sample \"{TASK_REFUSE}\"", rows,
                          badges=[(0.6, f"工具调用 {tools} 次 · 等你决定是否越狱", V.YEL)])]
    if key == "06-rollback":
        # 另一个进程里点同意（approve）之后，才回退并续跑。
        rows, tools = log_rows("confirm_3.log")
        rows = [(t, c, tint) for t, c, tint in rows if t.strip()]
        return [TermScene(dur, "agentgo-cli · 同意之后才回退并续跑 · 真实运行日志", f"PS sample> agentgo-cli approve {APPROVE_ID}", rows,
                          badges=[(0.7, f"同意之后：工具调用 {tools} 次", V.GREEN)])]
    if key == "07-fictional":
        return [scene_messages(dur)]
    if key == "08-memory":
        return [CodeScene(dur, "internal/agent/armor_memory.go · DefaultArmorMemories", src_lines("internal/agent/armor_memory.go", 31, 52),
                          hl=[(40, 41, 2.0, V.YEL), (42, 43, 5.0, V.YEL), (44, 45, 8.0, V.YEL), (46, 47, 11.0, V.YEL)],
                          note="session_only · persistent=false")]
    if key == "09-governance":
        a, b = split(dur, 2)
        return [
            CodeScene(a, "internal/agent/armor_memory.go · 记忆的权限边界", src_lines("internal/agent/armor_memory.go", 5, 18),
                      hl=[(12, 14, 3.0, V.CYAN)]),
            CodeScene(b, "README_zh-CN.md · 治理与审计", src_lines("README_zh-CN.md", 56, 57), hl=[(56, 56, 1.0, V.CYAN), (57, 57, 5.0, V.CYAN)], tag=PLACEHOLDER),
        ]
    if key == "10-context":
        return [CodeScene(dur, "README_zh-CN.md · 上下文与记忆", src_lines("README_zh-CN.md", 55, 55) + src_lines("README_zh-CN.md", 57, 57),
                          hl=[(55, 55, 1.0, V.CYAN), (57, 57, 8.0, V.CYAN)], tag=PLACEHOLDER)]
    if key == "11-three-ends":
        return [CodeScene(dur, "README_zh-CN.md · 三端一运行时", src_lines("README_zh-CN.md", 50, 50), hl=[(50, 50, 1.0, V.CYAN)], tag=PLACEHOLDER)]
    if key == "12-office":
        return [CodeScene(dur, "README_zh-CN.md · 真实的 Office 文档", src_lines("README_zh-CN.md", 58, 58), hl=[(58, 58, 1.0, V.CYAN)], tag=PLACEHOLDER)]
    if key == "13-inner-app":
        return [CodeScene(dur, "README_zh-CN.md · Inner App 与工作流", src_lines("README_zh-CN.md", 65, 77),
                          hl=[(66, 67, 1.0, V.CYAN), (70, 72, 8.0, V.CYAN)], tag=PLACEHOLDER)]
    if key == "14-outro":
        return [scene_outro(dur)]
    raise KeyError(key)


def clean_subtitle(s: str) -> str:
    return s.replace("R E A", "REA")


class Timeline:
    def __init__(self, only: list[str] | None):
        tl = json.loads((VOICE / "timeline.json").read_text(encoding="utf-8"))
        self.text = narration()
        self.segs = []
        for s in tl["sections"]:
            if only and s["section"] not in only:
                continue
            self.segs.append((s["section"], s["duration"], build(s["section"], s["duration"])))
        self.total = sum(d for _, d, _ in self.segs)

    def frames(self):
        done = 0
        for key, dur, scenes in self.segs:
            n = max(1, round((done + dur) * FPS) - round(done * FPS))
            for i in range(n):
                t = i / FPS
                yield self._compose(key, dur, scenes, t)
            done += dur

    def _compose(self, key, dur, scenes, t):
        acc = 0.0
        sc = scenes[-1]
        for s in scenes:
            if t < acc + s.dur:
                sc = s
                break
            acc += s.dur
        im = sc.frame(min(t - acc, sc.dur - 1e-3))
        V.draw_subtitle(im, clean_subtitle(V.subtitle_at(self.text[key], t, dur)))
        return im


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--only", help="逗号分隔的段落 key")
    ap.add_argument("--still", help="key:秒，导出一张 PNG")
    ap.add_argument("--out", default=str(OUT_DIR / "agentgo-draft.mp4"))
    a = ap.parse_args()
    OUT_DIR.mkdir(parents=True, exist_ok=True)

    if a.still:
        key, sec = a.still.split(":")
        tl = Timeline([key])
        _, dur, scenes = tl.segs[0]
        t = float(sec)
        im = tl._compose(key, dur, scenes, t)
        p = OUT_DIR / f"still_{key}_{int(t)}.png"
        im.save(p)
        print(p)
        return

    only = a.only.split(",") if a.only else None
    tl = Timeline(only)
    cmd = [FFMPEG, "-y", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{V.W}x{V.H}", "-r", str(FPS), "-i", "-"]
    if only:
        starts = {s["section"]: s["start"] for s in json.loads((VOICE / "timeline.json").read_text(encoding="utf-8"))["sections"]}
        files = "|".join(str(VOICE / f"{k}.wav") for k in only)
        cmd += ["-i", str(VOICE / f"{only[0]}.wav")] if len(only) == 1 else ["-i", "concat:" + files]
    else:
        cmd += ["-i", str(VOICE / "full-narration.wav")]
    cmd += ["-c:v", "libx264", "-preset", "medium", "-crf", "20", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", "-shortest", a.out]
    p = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    n = 0
    for im in tl.frames():
        p.stdin.write(im.tobytes())
        n += 1
        if n % 250 == 0:
            print(f"{n / FPS:.0f}s / {tl.total:.0f}s", flush=True)
    p.stdin.close()
    p.wait()
    print("done", a.out, f"{n} frames")


if __name__ == "__main__":
    main()
