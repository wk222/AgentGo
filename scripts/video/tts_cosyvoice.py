"""用 Fun-CosyVoice3-0.5B-2512 合成 AgentGo 视频旁白（文案直接取自 tts_agentgo.py 的 SECTIONS）。

    F:\\mambaforge\\envs\\oc-gopo-venv\\Scripts\\python.exe scripts/video/tts_cosyvoice.py
    ... --only 05-evidence            # 只重录一段
    ... --speed 0.95 --prompt path.wav --prompt-text "参考音频逐字文本"

环境：F:\\mambaforge\\envs\\oc-gopo-venv（继承 base 的 torch 2.10+cu130）。
模型：E:\\tmp\\cosy_models\\Fun-CosyVoice3-0.5B-2512（ModelScope 下载，不放 C 盘）。
CosyVoice3 没有内置音色，必须给参考音频；默认用官方自带的 zero_shot_prompt.wav。

torchaudio 2.10 的 load/save 依赖 torchcodec，这里换成 soundfile，不额外装包。
"""
from __future__ import annotations

import argparse
import ast
import json
import os
import sys
from pathlib import Path

import numpy as np
import soundfile as sf
import torch
import torchaudio

COSY_REPO = Path(r"E:\tmp\CosyVoice")
MODEL_DIR = Path(r"E:\tmp\cosy_models\Fun-CosyVoice3-0.5B-2512")
DEFAULT_PROMPT = COSY_REPO / "asset" / "zero_shot_prompt.wav"
DEFAULT_PROMPT_TEXT = "希望你以后能够做的比我还好呦。"

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "docs" / "video" / "agentgo-harness-jailbreak" / "cosyvoice3"


def _patch_torchaudio_io() -> None:
    """torchaudio>=2.9 把 load/save 交给 torchcodec；用 soundfile 顶替。"""

    def load(path, *args, **kwargs):  # noqa: ANN001
        data, sr = sf.read(str(path), dtype="float32", always_2d=True)
        return torch.from_numpy(data.T.copy()), sr

    def save(path, tensor, sample_rate, *args, **kwargs):  # noqa: ANN001
        arr = tensor.detach().cpu().numpy()
        if arr.ndim == 2:
            arr = arr.T
        sf.write(str(path), arr, sample_rate)

    torchaudio.load = load
    torchaudio.save = save


def _stub_numba_if_broken() -> None:
    """base 环境 numpy 1.23 < numba 要求的 1.24。whisper 只在词级时间戳(timing.py)用 numba，
    TTS 路径用不到，放一个直通装饰器的空壳，不去升级 base 的 numpy（会影响别的项目）。"""
    import types

    try:
        import numba  # noqa: F401
    except Exception:  # noqa: BLE001
        stub = types.ModuleType("numba")

        def _passthrough(*a, **k):  # noqa: ANN002, ANN003
            if len(a) == 1 and callable(a[0]) and not k:
                return a[0]
            return lambda f: f

        stub.jit = stub.njit = _passthrough
        stub.__version__ = "0.0-stub"
        for key in [k for k in sys.modules if k == "numba" or k.startswith("numba.")]:
            del sys.modules[key]
        sys.modules["numba"] = stub

    # cosyvoice.dataset.processor 顶部 import pyworld，仅训练特征提取用；推理不调用，不去编译安装。
    try:
        import pyworld  # noqa: F401
    except ImportError:
        sys.modules["pyworld"] = types.ModuleType("pyworld")


WETEXT_LOCAL = Path(r"E:\tmp\ms_cache\models\pengzhendong\wetext")


def _offline_wetext() -> None:
    """wetext 每次启动都 snapshot_download('pengzhendong/wetext')：
    1) 该仓库不登录拿不到 zh/tn（403），ZhNormalizer 初始化抛异常，CosyVoice 静默退回"无文本前端"，
       数字/英文不会被规整；
    2) 失败的文件每次启动都重试，白白多花约 1 分钟。
    做法：zh/tn 的 tagger.fst、verbalizer.fst 取自 WeTextProcessing 1.0.4.1 轮子（pip download 解包，不安装），
    放进 WETEXT_LOCAL/zh/tn；这里让该仓库直接返回本地目录，不联网。"""
    need = WETEXT_LOCAL / "zh" / "tn" / "tagger.fst"
    if not need.exists():
        print(f"警告: 缺 {need}，wetext 将联网重试并可能失败（文本规整会失效）", file=sys.stderr)
        return
    import modelscope

    orig = modelscope.snapshot_download

    def patched(model_id, *a, **k):  # noqa: ANN001, ANN002, ANN003
        if model_id == "pengzhendong/wetext":
            return str(WETEXT_LOCAL)
        return orig(model_id, *a, **k)

    modelscope.snapshot_download = patched


def _force_fp32_qwen2() -> None:
    """新版 transformers 的 from_pretrained 默认按 config 的 bfloat16 加载 Qwen2 骨干，
    CosyVoice 喂的是 float32 embedding -> 'Float and BFloat16' 报错。强制 float32。"""
    from transformers import Qwen2ForCausalLM

    orig = Qwen2ForCausalLM.from_pretrained.__func__

    def patched(cls, *a, **k):  # noqa: ANN001, ANN002, ANN003
        k.pop("dtype", None)
        k["torch_dtype"] = torch.float32
        return orig(cls, *a, **k)

    Qwen2ForCausalLM.from_pretrained = classmethod(patched)


def load_sections() -> list[tuple[str, str]]:
    """从 tts_agentgo.py 里用 ast 读 SECTIONS，避免 import edge_tts。"""
    src = (Path(__file__).parent / "tts_agentgo.py").read_text(encoding="utf-8")
    for node in ast.parse(src).body:
        if isinstance(node, ast.AnnAssign) and getattr(node.target, "id", "") == "SECTIONS":
            return ast.literal_eval(node.value)
    raise RuntimeError("tts_agentgo.py 里没找到 SECTIONS")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--only", default="", help="只合成某一段，如 05-evidence")
    ap.add_argument("--speed", type=float, default=1.0)
    ap.add_argument("--prompt", default=str(DEFAULT_PROMPT))
    ap.add_argument("--prompt-text", default=DEFAULT_PROMPT_TEXT)
    ap.add_argument("--tag", default="", help="输出子目录后缀，便于对比不同参数")
    args = ap.parse_args()

    _patch_torchaudio_io()
    _stub_numba_if_broken()
    # wetext 等会往 ~/.cache/modelscope 下载，别落到 C 盘
    os.environ.setdefault("MODELSCOPE_CACHE", r"E:\tmp\ms_cache")
    _force_fp32_qwen2()
    _offline_wetext()
    sys.path.insert(0, str(COSY_REPO))
    from cosyvoice.cli.cosyvoice import AutoModel  # noqa: E402

    model = AutoModel(model_dir=str(MODEL_DIR))
    sr = model.sample_rate
    out = OUT / args.tag if args.tag else OUT
    out.mkdir(parents=True, exist_ok=True)

    # CosyVoice3 要求 prompt_text 以 "You are a helpful assistant.<|endofprompt|>" 开头
    prompt_text = "You are a helpful assistant.<|endofprompt|>" + args.prompt_text

    timeline, cursor = [], 0.0
    wavs: list[np.ndarray] = []
    for name, text in load_sections():
        if args.only and name != args.only:
            continue
        chunks = []
        for res in model.inference_zero_shot(text, prompt_text, args.prompt, stream=False, speed=args.speed):
            chunks.append(res["tts_speech"])
        audio = torch.cat(chunks, dim=1)
        dur = audio.shape[1] / sr
        dest = out / f"{name}.wav"
        sf.write(str(dest), audio.squeeze(0).cpu().numpy(), sr)
        wavs.append(audio.squeeze(0).cpu().numpy())
        timeline.append({"section": name, "file": dest.name, "start": round(cursor, 2), "duration": round(dur, 2)})
        cursor += dur
        print(f"{name:18s} {dur:6.2f}s  total {cursor:6.2f}s", file=sys.stderr, flush=True)

    if not args.only:
        sf.write(str(out / "full-narration.wav"), np.concatenate(wavs), sr)
        (out / "timeline.json").write_text(
            json.dumps(
                {"model": "Fun-CosyVoice3-0.5B-2512", "speed": args.speed, "prompt": Path(args.prompt).name,
                 "total": round(cursor, 2), "sections": timeline},
                ensure_ascii=False, indent=2,
            ),
            encoding="utf-8",
        )
    print(f"完成 -> {out}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
