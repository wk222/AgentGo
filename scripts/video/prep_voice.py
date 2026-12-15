"""从 UP 主视频音轨里挑适合做 CosyVoice 参考音的干净人声片段。

    F:\\mambaforge\\envs\\oc-gopo-venv\\Scripts\\python.exe scripts/video/prep_voice.py \\
        E:\\tmp\\voices\\raw\\alpaca.wav --name alpaca --top 6

做的事（不装 demucs，只用已有环境）：
1. 20ms 帧能量分段，按停顿(>=0.35s)切句，合并成 6~14 秒的候选片段；
2. 用 CosyVoice 自带的 campplus 提取说话人嵌入，取中位数作为"主说话人"，
   丢掉相似度低的片段（游戏实况、别人的声音、纯音乐）；
3. 用底噪指标估计背景音：片段内最安静 10% 帧相对最响 90% 帧的 dB 差，越负越干净；
4. 按综合得分取前 N 个，导出 24kHz wav + whisper-small 转写 + metrics.json。

输出到 E:\\tmp\\voices\\clips\\<name>\\。转写只作参考，用作 prompt_text 前请你对着音频改对。
"""
from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path

import numpy as np
import soundfile as sf
import torch
import torchaudio
import torchaudio.compliance.kaldi as kaldi

os.environ.setdefault("MODELSCOPE_CACHE", r"E:\tmp\ms_cache")
CAMPPLUS = r"E:\tmp\cosy_models\Fun-CosyVoice3-0.5B-2512\campplus.onnx"
WHISPER = Path(r"E:\tmp\whisper\whisper-small")
WHISPER_TURBO = Path(r"E:\tmp\whisper\whisper-large-v3-turbo")  # 转写更准，用来出 prompt_text
OUT = Path(r"E:\tmp\voices\clips")
SR = 16000


def read_mono(path: str, sr: int) -> np.ndarray:
    data, rate = sf.read(path, dtype="float32", always_2d=True)
    mono = torch.from_numpy(data.mean(axis=1))
    if rate != sr:
        mono = torchaudio.functional.resample(mono, rate, sr)
    return mono.numpy()


def frame_db(x: np.ndarray, hop: int) -> np.ndarray:
    n = len(x) // hop
    fr = x[: n * hop].reshape(n, hop)
    rms = np.sqrt((fr**2).mean(axis=1) + 1e-10)
    return 20 * np.log10(rms + 1e-10)


def candidate_segments(x: np.ndarray, lo: float, hi: float, pause: float = 0.35) -> list[tuple[float, float]]:
    """按能量找说话区间，在停顿处切，凑成 lo~hi 秒的片段。pause 越小切得越碎（语速快的 UP 用 0.12）。"""
    hop = int(SR * 0.02)
    db = frame_db(x, hop)
    thr = max(np.percentile(db, 10) + 10, np.percentile(db, 95) - 28)
    voiced = db > thr
    # 填平 <pause 秒的短停顿，得到"句"
    gap = max(1, int(pause / 0.02))
    runs, start, last = [], None, None
    for i, v in enumerate(voiced):
        if v:
            if start is None:
                start = i
            elif i - last > gap:
                runs.append((start, last + 1))
                start = i
            last = i
    if start is not None:
        runs.append((start, last + 1))
    sents = [(a * 0.02, b * 0.02) for a, b in runs if (b - a) * 0.02 >= 0.8]

    segs, cur = [], None
    for a, b in sents:
        if cur is None:
            cur = [a, b]
        elif b - cur[0] <= hi and a - cur[1] <= max(0.9, pause * 2):
            cur[1] = b
        else:
            if cur[1] - cur[0] >= lo:
                segs.append(tuple(cur))
            cur = [a, b]
    if cur and cur[1] - cur[0] >= lo:
        segs.append(tuple(cur))
    return segs


def floor_db(seg: np.ndarray) -> float:
    """最安静 10% 帧减最响 90% 帧(dB)。越负说明停顿处越干净；接近 0 说明底下一直有背景音。"""
    db = frame_db(seg, int(SR * 0.02))
    return float(np.percentile(db, 10) - np.percentile(db, 90))


class Embedder:
    def __init__(self) -> None:
        import onnxruntime as ort

        opt = ort.SessionOptions()
        opt.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        opt.intra_op_num_threads = 1
        self.sess = ort.InferenceSession(CAMPPLUS, sess_options=opt, providers=["CPUExecutionProvider"])

    def __call__(self, wav16k: np.ndarray) -> np.ndarray:
        feat = kaldi.fbank(torch.from_numpy(wav16k).unsqueeze(0), num_mel_bins=80, dither=0, sample_frequency=SR)
        feat = feat - feat.mean(dim=0, keepdim=True)
        e = self.sess.run(None, {self.sess.get_inputs()[0].name: feat.unsqueeze(0).numpy()})[0].flatten()
        return e / (np.linalg.norm(e) + 1e-9)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("audio")
    ap.add_argument("--name", required=True)
    ap.add_argument("--top", type=int, default=6)
    ap.add_argument("--min", type=float, default=6.0)
    ap.add_argument("--max", type=float, default=14.0)
    ap.add_argument("--no-asr", action="store_true")
    ap.add_argument("--pause", type=float, default=0.35, help="切句的最小停顿秒数")
    ap.add_argument("--asr-model", default=str(WHISPER_TURBO), help="转写模型目录")
    ap.add_argument("--prompt-ids", action="store_true", help="给 whisper 加简体提示词（可能截断，默认关）")
    args = ap.parse_args()

    x16 = read_mono(args.audio, SR)
    x24 = read_mono(args.audio, 24000)
    segs = candidate_segments(x16, args.min, args.max, args.pause)
    print(f"候选片段 {len(segs)} 个（总长 {len(x16)/SR:.0f}s）", flush=True)

    emb = Embedder()
    rows = []
    for a, b in segs:
        seg = x16[int(a * SR): int(b * SR)]
        rows.append({"start": a, "end": b, "emb": emb(seg), "floor_db": floor_db(seg)})
    embs = np.stack([r["emb"] for r in rows])
    # 主说话人：先用全体中位数，再迭代一次只用相似度高的一半
    cent = np.median(embs, axis=0)
    cent /= np.linalg.norm(cent)
    for _ in range(2):
        sims = embs @ cent
        keep = sims >= np.percentile(sims, 50)
        cent = embs[keep].mean(axis=0)
        cent /= np.linalg.norm(cent)
    sims = embs @ cent
    for r, s in zip(rows, sims):
        r["sim"] = float(s)

    # 得分：越像主说话人越好，底噪越低越好
    for r in rows:
        r["score"] = r["sim"] * 1.0 + (-r["floor_db"]) / 60.0
    good = [r for r in rows if r["sim"] >= 0.6]
    good.sort(key=lambda r: -r["score"])
    pick = good[: args.top]
    print(f"相似度>=0.6 的 {len(good)} 个，取前 {len(pick)}", flush=True)

    outdir = OUT / args.name
    outdir.mkdir(parents=True, exist_ok=True)
    asr = None
    gen_kwargs = {"language": "zh", "task": "transcribe"}
    if not args.no_asr:
        from transformers import pipeline

        asr_dir = Path(args.asr_model)
        asr = pipeline("automatic-speech-recognition", model=str(asr_dir), device=0 if torch.cuda.is_available() else -1,
                       torch_dtype=torch.float16 if torch.cuda.is_available() else torch.float32, chunk_length_s=30)
        if args.prompt_ids:
            # 简体提示词能压住繁体输出，但 turbo 上实测会让部分片段被截断，默认关
            ids = asr.tokenizer.get_prompt_ids("以下是普通话的句子，使用简体中文。", return_tensors="pt")
            gen_kwargs["prompt_ids"] = ids.to(asr.device)
    meta = []
    for i, r in enumerate(pick, 1):
        clip = x24[int(r["start"] * 24000): int(r["end"] * 24000)]
        p = outdir / f"{i:02d}.wav"
        sf.write(str(p), clip, 24000)
        text = ""
        if asr is not None:
            c16 = x16[int(r["start"] * SR): int(r["end"] * SR)]
            text = asr({"raw": c16.astype(np.float32), "sampling_rate": SR}, generate_kwargs=gen_kwargs)["text"].strip()
            # whisper 有时把提示词本身回显出来，去掉
            text = text.replace("以下是普通话的句子，使用简体中文。", "").strip()
        item = {"file": p.name, "start": round(r["start"], 2), "end": round(r["end"], 2), "dur": round(r["end"] - r["start"], 1),
                "sim": round(r["sim"], 3), "floor_db": round(r["floor_db"], 1), "text": text}
        meta.append(item)
        print(f"{p.name}  {item['dur']:4.1f}s  sim={item['sim']:.2f}  floor={item['floor_db']:6.1f}dB  {text[:40]}", flush=True)
    np.save(outdir / "centroid.npy", cent)
    (outdir / "metrics.json").write_text(json.dumps(meta, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"-> {outdir}", flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
