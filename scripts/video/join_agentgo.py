"""Join the per-section mp3s into one narration track with short gaps.

    python scripts/video/join_agentgo.py

Reads <out>/<voice>/timeline.json and writes <out>/<voice>/full-narration.mp3
plus a re-timed timeline (the gaps shift every section's start).
"""

from __future__ import annotations

import json
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "docs" / "video" / "agentgo-harness-jailbreak"
GAP = 0.45  # seconds of silence between sections


def ffmpeg() -> str:
    exe = shutil.which("ffmpeg")
    if not exe:
        raise SystemExit("ffmpeg not on PATH")
    return exe


def join(voice_dir: Path) -> None:
    timeline = json.loads((voice_dir / "timeline.json").read_text(encoding="utf-8"))
    sections = timeline["sections"]

    args = [ffmpeg(), "-y", "-loglevel", "error"]
    for s in sections:
        args += ["-i", str(voice_dir / s["file"])]

    n = len(sections)
    chains = []
    for i in range(n):
        # apad extends each section by the gap; the last one keeps its length.
        if i < n - 1:
            chains.append(f"[{i}:a]apad=pad_dur={GAP}[a{i}]")
        else:
            chains.append(f"[{i}:a]anull[a{i}]")
    chains.append("".join(f"[a{i}]" for i in range(n)) + f"concat=n={n}:v=0:a=1[out]")

    out = voice_dir / "full-narration.mp3"
    args += ["-filter_complex", ";".join(chains), "-map", "[out]", "-c:a", "libmp3lame", "-b:a", "128k", str(out)]
    proc = subprocess.run(args, capture_output=True, text=True)
    if proc.returncode != 0:
        raise SystemExit(f"ffmpeg failed: {proc.stderr.strip()[:500]}")

    # Re-time: each section starts after all previous audio plus all gaps.
    cursor = 0.0
    for i, s in enumerate(sections):
        s["start_with_gaps"] = round(cursor, 2)
        cursor += s["duration"] + (GAP if i < n - 1 else 0.0)
    timeline["total_with_gaps"] = round(cursor, 2)
    timeline["gap"] = GAP
    (voice_dir / "timeline.json").write_text(json.dumps(timeline, ensure_ascii=False, indent=2), encoding="utf-8")
    size_kb = out.stat().st_size // 1024
    print(f"{voice_dir.name}: {timeline['total_with_gaps']}s  {size_kb} KB  -> {out.name}")


def main() -> int:
    voices = [d for d in OUT.iterdir() if d.is_dir() and (d / "timeline.json").exists()]
    if not voices:
        raise SystemExit(f"no voices under {OUT}")
    for v in sorted(voices):
        join(v)
    return 0


if __name__ == "__main__":
    sys.exit(main())
