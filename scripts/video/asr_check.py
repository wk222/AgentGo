"""回听校验：用 whisper-small 转写 TTS 产物，与文案做字符级对比，量化漏读/多读。

    F:\\mambaforge\\envs\\oc-gopo-venv\\Scripts\\python.exe scripts/video/asr_check.py <音频目录> [--sections 01-hook,...]

目录里要有 NN-name.wav / .mp3。模型从 ModelScope 的 openai-mirror/whisper-small 下载到 E 盘。
指标：
  coverage  文案里的字有多少被转写覆盖（漏读看这个）
  extra     转写里多出文案之外的字（乱读/重复看这个）
两者都用 difflib 的最长公共子序列近似，ASR 自带错字，所以只看相对差异：
coverage >= 0.9 基本可用，< 0.8 要重录。
"""
from __future__ import annotations

import argparse
import ast
import difflib
import os
import re
import sys
from pathlib import Path

os.environ.setdefault("MODELSCOPE_CACHE", r"E:\tmp\ms_cache")
MODEL_DIR = Path(r"E:\tmp\whisper\whisper-small")


def load_sections() -> dict[str, str]:
    src = (Path(__file__).parent / "tts_agentgo.py").read_text(encoding="utf-8")
    for node in ast.parse(src).body:
        if isinstance(node, ast.AnnAssign) and getattr(node.target, "id", "") == "SECTIONS":
            return dict(ast.literal_eval(node.value))
    raise RuntimeError("SECTIONS not found")


def norm(s: str) -> str:
    """只留汉字和字母数字，去掉标点与空白；英文转小写。"""
    return re.sub(r"[^\u4e00-\u9fffA-Za-z0-9]", "", s).lower()


def ensure_model() -> Path:
    if (MODEL_DIR / "config.json").exists() and any(MODEL_DIR.glob("*.safetensors")):
        return MODEL_DIR
    from modelscope import snapshot_download

    MODEL_DIR.parent.mkdir(parents=True, exist_ok=True)
    snapshot_download(
        "openai-mirror/whisper-small",
        local_dir=str(MODEL_DIR),
        allow_patterns=["*.json", "*.txt", "model.safetensors"],
    )
    return MODEL_DIR


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("audio_dir")
    ap.add_argument("--sections", default="")
    args = ap.parse_args()

    import numpy as np
    import soundfile as sf
    import torch
    from transformers import pipeline

    model_dir = ensure_model()
    device = 0 if torch.cuda.is_available() else -1
    asr = pipeline(
        "automatic-speech-recognition",
        model=str(model_dir),
        device=device,
        torch_dtype=torch.float16 if device == 0 else torch.float32,
        chunk_length_s=30,
    )
    texts = load_sections()
    want = set(filter(None, args.sections.split(",")))
    rows = []
    for name, text in texts.items():
        if want and name not in want:
            continue
        files = list(Path(args.audio_dir).glob(f"{name}.*"))
        files = [f for f in files if f.suffix.lower() in (".wav", ".mp3")]
        if not files:
            continue
        data, sr = sf.read(str(files[0]), dtype="float32", always_2d=True)
        mono = data.mean(axis=1)
        if sr != 16000:
            import torchaudio.functional as AF

            mono = AF.resample(torch.from_numpy(mono), sr, 16000).numpy()
        out = asr({"raw": mono.astype(np.float32), "sampling_rate": 16000}, generate_kwargs={"language": "zh", "task": "transcribe"})
        hyp = out["text"]
        a, b = norm(text), norm(hyp)
        sm = difflib.SequenceMatcher(None, a, b, autojunk=False)
        matched = sum(m.size for m in sm.get_matching_blocks())
        cov = matched / max(len(a), 1)
        extra = (len(b) - matched) / max(len(b), 1)
        rows.append((name, len(mono) / 16000, len(a), cov, extra, hyp))
        print(f"{name:18s} {len(mono)/16000:6.1f}s  字{len(a):4d}  coverage={cov:.2f}  extra={extra:.2f}", flush=True)
    if rows:
        avg = sum(r[3] for r in rows) / len(rows)
        print(f"平均 coverage={avg:.2f}")
        print("--- 转写文本 ---")
        for r in rows:
            print(f"[{r[0]}] {r[5]}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
