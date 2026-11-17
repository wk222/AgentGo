"""Fail when a stylesheet Mate loads reads a CSS variable or an animation nobody defines.

Mate reuses AgentGo's chat and settings CSS, which read a fixed set of variable names (--bg, --border,
--surface-2 ...) and a few @keyframes. Those are defined by AgentGo's own tokens and chrome stylesheets,
which Mate does not load; Mate's theme/ files have to define every one it needs, otherwise the property
silently falls back to its initial value (a transparent background, no border, no animation) and nobody
notices until a screenshot.

Usage:  python scripts/check-css-vars.py            (exit 1 when something is missing)
"""
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent.parent          # products/mate/frontend
REPO = HERE.parent.parent.parent                       # repo root
SRC = REPO / "frontend" / "src"

# What Mate loads (see src/main.ts) plus the components it renders, whose own CSS and inline
# styles are read as well.
CSS_FILES = [
    *sorted((HERE / "src" / "theme").glob("*.css")),
    SRC / "shared" / "styles" / "ui.css",
    SRC / "styles" / "chat-aui.css",
    SRC / "styles" / "refined-ui.css",
    *sorted((SRC / "features" / "chat").glob("*.css")),
    *sorted((SRC / "features" / "settings").glob("*.css")),
]
CODE_DIRS = [HERE / "src", SRC / "features" / "chat", SRC / "features" / "settings", SRC / "shared" / "ui"]

DECL = re.compile(r"(--[a-zA-Z0-9_-]+)\s*:")
USE = re.compile(r"var\(\s*(--[a-zA-Z0-9_-]+)\s*(,)?")
KEYFRAMES = re.compile(r"@keyframes\s+([\w-]+)")
ANIMATION = re.compile(r"animation(?:-name)?\s*:\s*([^;}]+)")
# Words that can appear in an animation shorthand without being the animation's name.
ANIMATION_WORDS = set(
    "ease linear infinite alternate alternate-reverse forwards backwards both none normal reverse running "
    "paused ease-in ease-out ease-in-out step-start step-end initial inherit unset".split()
)


def read(p: Path) -> str:
    return p.read_text(encoding="utf-8", errors="replace")


declared: set[str] = set()
uses: dict[str, list[tuple[str, int, bool]]] = {}
frames_defined: set[str] = set()
frames_used: dict[str, list[str]] = {}


def scan(path: Path, is_css: bool) -> None:
    rel = str(path.relative_to(REPO))
    for no, line in enumerate(read(path).splitlines(), 1):
        for m in DECL.finditer(line):
            declared.add(m.group(1))
        for m in USE.finditer(line):
            uses.setdefault(m.group(1), []).append((rel, no, bool(m.group(2))))
        if not is_css:
            continue
        for m in KEYFRAMES.finditer(line):
            frames_defined.add(m.group(1))
        m = ANIMATION.search(line)
        if m:
            for tok in re.split(r"[\s,]+", m.group(1).strip()):
                if re.fullmatch(r"[a-zA-Z_][\w-]*", tok) and tok not in ANIMATION_WORDS and tok != "var":
                    frames_used.setdefault(tok, []).append(f"{rel}:{no}")


for f in CSS_FILES:
    if f.exists():
        scan(f, True)
for d in CODE_DIRS:
    for f in sorted(list(d.rglob("*.tsx")) + list(d.rglob("*.ts"))):
        scan(f, False)

missing = {name: sites for name, sites in uses.items() if name not in declared}
hard = {name: sites for name, sites in missing.items() if not all(s[2] for s in sites)}
soft = {name: sites for name, sites in missing.items() if name not in hard}
frames_missing = {name: where for name, where in frames_used.items() if name not in frames_defined}

for name in sorted(hard):
    sites = [s for s in hard[name] if not s[2]]
    where = ", ".join(f"{f}:{n}" for f, n, _ in sites[:3])
    print(f"MISSING variable {name}  ({len(sites)} use{'s' if len(sites) != 1 else ''}: {where})")
for name in sorted(frames_missing):
    print(f"MISSING @keyframes {name}  ({', '.join(frames_missing[name][:3])})")
if soft:
    print("variables with a fallback in every use (fine): " + ", ".join(sorted(soft)))

print(
    f"{len(declared)} variables defined, {len(uses)} read, {len(hard)} missing; "
    f"{len(frames_defined)} keyframes defined, {len(frames_used)} used, {len(frames_missing)} missing"
)
sys.exit(1 if hard or frames_missing else 0)
