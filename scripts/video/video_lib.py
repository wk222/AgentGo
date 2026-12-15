"""渲染 AgentGo 介绍视频用的绘图原语与场景类（PIL）。

场景只负责「某一时刻画面长什么样」，由 render_agentgo.py 逐帧调用并喂给 ffmpeg。
画面素材必须来自真实日志 / 源码 / 请求 dump，这里不画任何仿造的界面。
"""
from __future__ import annotations

import re
import unicodedata
from functools import lru_cache

from PIL import Image, ImageDraw, ImageFont

W, H = 1920, 1080
FONT_DIR = r"C:\Windows\Fonts"

BG = (13, 17, 23)
PANEL = (22, 27, 34)
BORDER = (48, 54, 61)
TXT = (230, 237, 243)
DIM = (139, 148, 158)
CYAN = (121, 192, 255)
GREEN = (126, 231, 135)
RED = (255, 123, 114)
YEL = (255, 215, 90)
PURPLE = (210, 168, 255)
ORANGE = (255, 166, 87)
COMMENT = (110, 160, 120)

BODY = (60, 104, 1860, 884)  # 内容面板
CELL = 12
ROW_H = 30
MONO_SIZE = 22
CJK_SIZE = 22
COLS = (BODY[2] - BODY[0] - 48) // CELL
ROWS = (BODY[3] - BODY[1] - 32) // ROW_H

_SYMBOLS = set("▸✓✗⚡•→←↑↓●○■□★☆✔✘")


@lru_cache(maxsize=64)
def font(name: str, size: int) -> ImageFont.FreeTypeFont:
    return ImageFont.truetype(f"{FONT_DIR}\\{name}", size)


def ui(size: int, bold: bool = False) -> ImageFont.FreeTypeFont:
    return font("msyhbd.ttc" if bold else "msyh.ttc", size)


def ease(x: float) -> float:
    x = max(0.0, min(1.0, x))
    return x * x * (3 - 2 * x)


def is_wide(ch: str) -> bool:
    return unicodedata.east_asian_width(ch) in ("W", "F")


def cells(s: str) -> int:
    return sum(2 if is_wide(c) else 1 for c in s)


def clip_cells(s: str, maxc: int) -> str:
    if cells(s) <= maxc:
        return s
    out, n = [], 0
    for c in s:
        w = 2 if is_wide(c) else 1
        if n + w > maxc - 1:
            break
        out.append(c)
        n += w
    return "".join(out) + "…"


def wrap_cells(s: str, maxc: int) -> list[str]:
    if s == "":
        return [""]
    out, cur, n = [], [], 0
    for c in s:
        w = 2 if is_wide(c) else 1
        if n + w > maxc:
            out.append("".join(cur))
            cur, n = [], 0
        cur.append(c)
        n += w
    out.append("".join(cur))
    return out


def draw_mono(d: ImageDraw.ImageDraw, x: int, base_y: int, text: str, fill, bold: bool = False) -> int:
    """按字符网格画等宽文本（CJK 占两格），返回结束 x。"""
    mono = font("consolab.ttf" if bold else "consola.ttf", MONO_SIZE)
    cjk = ui(CJK_SIZE, bold)
    sym = font("seguisym.ttf", MONO_SIZE)
    for ch in text:
        if ch == "⚡":  # 微软雅黑和等宽字体都没有这个字形，用 emoji 字体画
            d.text((x, base_y), ch, font=font("seguiemj.ttf", 20), embedded_color=True, anchor="ls")
            x += CELL * 2
            continue
        if is_wide(ch):
            d.text((x, base_y), ch, font=cjk, fill=fill, anchor="ls")
            x += CELL * 2
            continue
        f = sym if ch in _SYMBOLS else mono
        d.text((x, base_y), ch, font=f, fill=fill, anchor="ls")
        x += CELL
    return x


@lru_cache(maxsize=4096)
def mono_line(text: str, fill, bold: bool = False, tint=None) -> Image.Image:
    """预渲染一行等宽文本（带可选底色），后续只做 paste。"""
    w = BODY[2] - BODY[0] - 32
    im = Image.new("RGBA", (w, ROW_H), (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    if tint:
        d.rectangle((0, 0, w, ROW_H - 1), fill=tint)
    draw_mono(d, 8, ROW_H - 8, text, fill, bold)
    return im


def text_w(s: str, f) -> int:
    return int(f.getlength(s))


def wrap_ui(s: str, f, max_w: int) -> list[str]:
    lines: list[str] = []
    for para in s.split("\n"):
        cur = ""
        for ch in para:
            if text_w(cur + ch, f) > max_w and cur:
                lines.append(cur)
                cur = ch
            else:
                cur += ch
        lines.append(cur)
    return lines


_BASE_CACHE: dict[str, Image.Image] = {}


def base_frame(title: str, tag: str = "") -> Image.Image:
    key = title + "\0" + tag
    if key in _BASE_CACHE:
        return _BASE_CACHE[key].copy()
    im = Image.new("RGB", (W, H), BG)
    d = ImageDraw.Draw(im)
    d.rounded_rectangle((60, 30, 1860, 90), radius=12, fill=PANEL, outline=BORDER)
    for i, c in enumerate(((255, 95, 86), (255, 189, 46), (39, 201, 63))):
        d.ellipse((84 + i * 30, 51, 100 + i * 30, 67), fill=c)
    d.text((200, 60), title, font=ui(26), fill=DIM, anchor="lm")
    if tag:
        tw = text_w(tag, ui(22, True))
        d.rounded_rectangle((1840 - tw - 28, 40, 1840, 80), radius=8, fill=(70, 50, 12), outline=YEL)
        d.text((1840 - tw - 14, 60), tag, font=ui(22, True), fill=YEL, anchor="lm")
    d.rounded_rectangle(BODY, radius=12, fill=PANEL, outline=BORDER)
    _BASE_CACHE[key] = im
    return im.copy()


def draw_subtitle(im: Image.Image, text: str) -> None:
    if not text:
        return
    f = ui(40, True)
    lines = wrap_ui(text, f, 1640)[:2]
    lh = 56
    top = 1060 - lh * len(lines) - 16
    ov = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    od.rounded_rectangle((120, top - 8, 1800, 1060), radius=14, fill=(0, 0, 0, 170))
    im.paste(Image.alpha_composite(im.convert("RGBA"), ov).convert("RGB"))
    d = ImageDraw.Draw(im)
    for i, ln in enumerate(lines):
        d.text((W // 2, top + i * lh + lh // 2 - 4), ln, font=f, fill=(255, 255, 255), anchor="mm")


def badge(im: Image.Image, text: str, color, alpha: float = 1.0, y: int = 800) -> None:
    f = ui(34, True)
    tw = text_w(text, f)
    box = (BODY[2] - tw - 90, y - 34, BODY[2] - 30, y + 34)
    ov = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    a = int(235 * alpha)
    od.rounded_rectangle(box, radius=14, fill=(13, 17, 23, a), outline=color + (int(255 * alpha),), width=3)
    od.text((box[0] + 30, y), text, font=f, fill=color + (int(255 * alpha),), anchor="lm")
    im.paste(Image.alpha_composite(im.convert("RGBA"), ov).convert("RGB"))


class Scene:
    title = ""
    tag = ""

    def __init__(self, dur: float):
        self.dur = dur

    def frame(self, t: float) -> Image.Image:
        raise NotImplementedError


class TermScene(Scene):
    """终端回放：真实日志按时间逐行出现。lines = [(text, color, tint|None)]"""

    def __init__(self, dur, title, prompt, lines, badges=(), tag=""):
        super().__init__(dur)
        self.title, self.tag, self.prompt = title, tag, prompt
        self.lines = [(clip_cells(t, COLS - 2), c, tint) for t, c, tint in lines]
        self.badges = badges  # [(t_frac, text, color)]
        self.type_dur = min(2.6, dur * 0.16)
        self.t0 = self.type_dur + 0.25
        self.t1 = dur * 0.92

    def _visible(self, t: float) -> int:
        if t < self.t0:
            return 0
        n = len(self.lines)
        return min(n, int(n * ease((t - self.t0) / max(0.1, self.t1 - self.t0)) + 0.999))

    def frame(self, t: float) -> Image.Image:
        im = base_frame(self.title, self.tag)
        n_typed = int(len(self.prompt) * min(1.0, t / self.type_dur))
        rows: list[tuple[str, tuple, tuple | None, bool]] = [(self.prompt[:n_typed], GREEN, None, False)]
        for text, col, tint in self.lines[: self._visible(t)]:
            rows.append((text, col, tint, False))
        rows = rows[-(ROWS - 2) :]  # 下面两行留给徽章，避免盖住日志
        y = BODY[1] + 16
        for text, col, tint, bold in rows:
            im.paste(mono_line(text, col, bold, tint), (BODY[0] + 16, y), mono_line(text, col, bold, tint))
            y += ROW_H
        if int(t * 2) % 2 == 0:
            cx = BODY[0] + 24 + CELL * cells(rows[-1][0])
            ImageDraw.Draw(im).rectangle((cx, y - ROW_H + 6, cx + CELL - 2, y - 6), fill=TXT)
        for frac, text, color in self.badges:
            a = ease((t - frac * self.dur) / 0.5)
            if a > 0:
                badge(im, text, color, a)
        return im


class CodeScene(Scene):
    """源码 / 文档展示：长行自动折行，可滚动，可按时间亮起高亮区间。

    lines: [(lineno, text)]；hl: [(first_lineno, last_lineno, t_on, color)]
    """

    def __init__(self, dur, title, lines, hl=(), scroll=None, tag="", note=""):
        super().__init__(dur)
        self.title, self.tag, self.note = title, tag, note
        self.hl = hl
        self.scroll = scroll or (0, 0)
        self.rows: list[tuple[int | None, str, int]] = []
        gutter = 6
        for no, text in lines:
            parts = wrap_cells(text.rstrip("\n").replace("\t", "    "), COLS - gutter - 2)
            for i, p in enumerate(parts):
                self.rows.append((no if i == 0 else None, p, no))

    def frame(self, t: float) -> Image.Image:
        im = base_frame(self.title, self.tag)
        top0, top1 = self.scroll
        top = int(top0 + (top1 - top0) * ease((t - self.dur * 0.1) / (self.dur * 0.8)))
        d = ImageDraw.Draw(im)
        y = BODY[1] + 16
        for no, text, src in self.rows[top : top + ROWS]:
            tint = None
            for a, b, t_on, color in self.hl:
                if a <= src <= b and t >= t_on:
                    k = ease((t - t_on) / 0.4)
                    tint = tuple(int(c * 0.28 * k) for c in color) + (int(255 * k),)
            col = COMMENT if text.lstrip().startswith("//") else TXT
            gut = (f"{no:>4} " if no is not None else "     ")
            line = mono_line(gut + " " + text, col, False, tint)
            im.paste(line, (BODY[0] + 16, y), line)
            y += ROW_H
        if self.note:
            f = ui(26, True)
            tw = text_w(self.note, f)
            d.rounded_rectangle((BODY[2] - tw - 70, BODY[3] - 62, BODY[2] - 24, BODY[3] - 18), radius=10, fill=(13, 17, 23), outline=CYAN)
            d.text((BODY[2] - tw - 47, BODY[3] - 40), self.note, font=f, fill=CYAN, anchor="lm")
        return im


class CustomScene(Scene):
    def __init__(self, dur, title, fn, tag=""):
        super().__init__(dur)
        self.title, self.tag, self.fn = title, tag, fn

    def frame(self, t: float) -> Image.Image:
        im = base_frame(self.title, self.tag)
        self.fn(im, ImageDraw.Draw(im), t, self.dur)
        return im


_SENT = re.compile(r"[^。！？\n]+[。！？]?")


def subtitle_at(text: str, t: float, dur: float) -> str:
    """按字数比例把旁白切成句子，返回 t 时刻应显示的那一句。"""
    sents = [s.strip() for s in _SENT.findall(text) if s.strip()]
    if not sents:
        return ""
    total = sum(len(s) for s in sents)
    acc = 0.0
    for s in sents:
        acc += len(s) / total * dur
        if t < acc:
            return s
    return sents[-1]
