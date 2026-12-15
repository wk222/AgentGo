"""用 CosyVoice3 融合两个说话人的音色，并用说话人嵌入量化"到底混了没有"。

    PY=F:\\mambaforge\\envs\\oc-gopo-venv\\Scripts\\python.exe
    # 扫描评估：对每种混法/权重合成同一句话，算输出与 A/B 的相似度
    $PY scripts/video/tts_cosyvoice_mix.py --eval
    # 正式合成：w 是 A 的权重（0~1）
    $PY scripts/video/tts_cosyvoice_mix.py --mode concat --w 0.5 --text "要念的话" --out E:\\tmp\\voices\\mix\\x.wav

两种混法：
  embed   提示音(梅尔/语音token/文本)只取 --base 那一个人，说话人嵌入按 w 加权平均。
          最省事，但 DiT 主要看提示音梅尔，嵌入只是辅助，混合程度通常有限。
  concat  把 A、B 两段参考音拼成一条提示音，文本也拼起来。模型同时"看到"两个人。
参考片段由 prep_voice.py 产出（E:\\tmp\\voices\\clips\\<name>\\NN.wav + metrics.json）。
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

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import tts_cosyvoice as base  # noqa: E402  复用兼容补丁与路径常量
from prep_voice import Embedder  # noqa: E402

CLIPS = Path(r"E:\tmp\voices\clips")
MIX_OUT = Path(r"E:\tmp\voices\mix")
TEST_TEXT = (
    "很多人做逆向 agent，第一反应是找一个更强的逆向工具库。"
    "跑一段时间你会发现：工具不缺，模型不干活。"
)


def load_clip(name: str, idx: int) -> tuple[str, str]:
    meta = json.loads((CLIPS / name / "metrics.json").read_text(encoding="utf-8"))
    m = meta[idx - 1]
    return str(CLIPS / name / m["file"]), m["text"]


def write_concat(a: str, b: str, dest: Path) -> Path:
    xa, sra = sf.read(a, dtype="float32", always_2d=True)
    xb, srb = sf.read(b, dtype="float32", always_2d=True)
    assert sra == srb, "两段参考音采样率不一致"
    gap = np.zeros((int(0.25 * sra), xa.shape[1]), dtype="float32")
    sf.write(str(dest), np.concatenate([xa, gap, xb]), sra)
    return dest


class Mixer:
    def __init__(self) -> None:
        base._patch_torchaudio_io()
        base._stub_numba_if_broken()
        os.environ.setdefault("MODELSCOPE_CACHE", r"E:\tmp\ms_cache")
        base._force_fp32_qwen2()
        base._offline_wetext()
        sys.path.insert(0, str(base.COSY_REPO))
        from cosyvoice.cli.cosyvoice import AutoModel

        self.model = AutoModel(model_dir=str(base.MODEL_DIR))
        self.sr = self.model.sample_rate
        self._orig_emb = self.model.frontend._extract_spk_embedding
        self._cache: dict[str, torch.Tensor] = {}
        self.scorer = Embedder()

    def emb(self, wav: str) -> torch.Tensor:
        if wav not in self._cache:
            self._cache[wav] = torch.nn.functional.normalize(self._orig_emb(wav), dim=-1)
        return self._cache[wav]

    def synth(self, text: str, prompt_wav: str, prompt_text: str, speed: float = 1.0,
              mix: tuple[str, str, float] | None = None) -> np.ndarray:
        """mix=(wavA, wavB, w) 时，说话人嵌入换成 w*A+(1-w)*B（再归一化）。"""
        fe = self.model.frontend
        if mix:
            a, b, w = mix
            e = torch.nn.functional.normalize(w * self.emb(a) + (1 - w) * self.emb(b), dim=-1)
            fe._extract_spk_embedding = lambda _wav, e=e: e
        else:
            fe._extract_spk_embedding = self._orig_emb
        pt = "You are a helpful assistant.<|endofprompt|>" + prompt_text
        chunks = [r["tts_speech"] for r in self.model.inference_zero_shot(text, pt, prompt_wav, stream=False, speed=speed)]
        fe._extract_spk_embedding = self._orig_emb
        return torch.cat(chunks, dim=1).squeeze(0).cpu().numpy()

    def score(self, wav24k: np.ndarray, centroids: dict[str, np.ndarray]) -> dict[str, float]:
        import torchaudio

        x16 = torchaudio.functional.resample(torch.from_numpy(wav24k), self.sr, 16000).numpy()
        e = self.scorer(x16)
        return {k: float(e @ c) for k, c in centroids.items()}


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--a", default="alpaca", help="UP A 的 clips 目录名")
    ap.add_argument("--b", default="scout", help="UP B 的 clips 目录名")
    ap.add_argument("--a-idx", type=int, default=1)
    ap.add_argument("--b-idx", type=int, default=1)
    ap.add_argument("--mode", choices=["embed", "concat"], default="concat")
    ap.add_argument("--base", choices=["a", "b"], default="a", help="embed 模式下提示音取谁")
    ap.add_argument("--w", type=float, default=0.5, help="A 的权重")
    ap.add_argument("--text", default=TEST_TEXT)
    ap.add_argument("--out", default="")
    ap.add_argument("--eval", action="store_true", help="扫描 embed/concat × 权重，打印相似度表")
    ap.add_argument("--speed", type=float, default=1.0)
    ap.add_argument("--ws", default="", help="逗号分隔的多个权重，如 --ws=0.1,0.05,0,-0.1")
    ap.add_argument("--narrate", action="store_true", help="用 SECTIONS 合成整段旁白（配合 --mode/--base/--w）")
    ap.add_argument("--out-dir", default=r"E:\tmp\voices\final")
    ap.add_argument("--only", default="", help="--narrate 时只重录这些段（逗号分隔 key），其余沿用盘上的 wav")
    args = ap.parse_args()

    wa, ta = load_clip(args.a, args.a_idx)
    wb, tb = load_clip(args.b, args.b_idx)
    ca = np.load(CLIPS / args.a / "centroid.npy")
    cb = np.load(CLIPS / args.b / "centroid.npy")
    cents = {args.a: ca, args.b: cb}
    print(f"A={args.a}#{args.a_idx}: {ta}\nB={args.b}#{args.b_idx}: {tb}", flush=True)
    print(f"A、B 本身的相似度(cos) = {float(ca @ cb):.3f}（越低说明两人越不像，混合才有意义）", flush=True)

    mx = Mixer()
    MIX_OUT.mkdir(parents=True, exist_ok=True)
    cat_wav = write_concat(wa, wb, MIX_OUT / "_prompt_concat.wav")
    cat_text = ta + tb

    def run(mode: str, w: float, text: str | None = None) -> np.ndarray:
        text = text or args.text
        if mode == "embed":
            pw, pt = (wa, ta) if args.base == "a" else (wb, tb)
            return mx.synth(text, pw, pt, args.speed, mix=(wa, wb, w))
        return mx.synth(text, str(cat_wav), cat_text, args.speed)

    if args.narrate:
        # 整段旁白：文案取自 tts_agentgo.py 的 SECTIONS。输出放 E 盘（模仿真人声线，不进仓库）。
        outdir = Path(args.out_dir)
        outdir.mkdir(parents=True, exist_ok=True)
        only = {v for v in args.only.split(",") if v}
        timeline, cursor, wavs = [], 0.0, []
        for name, text in base.load_sections():
            dest = outdir / f"{name}.wav"
            if only and name not in only and dest.exists():
                y, _sr = sf.read(str(dest), dtype="float32")  # 不重录的段直接读盘上的
            else:
                y = run(args.mode, args.w, text)
                sf.write(str(dest), y, mx.sr)
            s = mx.score(y, cents)
            dur = len(y) / mx.sr
            timeline.append({"section": name, "file": dest.name, "start": round(cursor, 2), "duration": round(dur, 2),
                             **{f"sim_{k}": round(v, 3) for k, v in s.items()}})
            cursor += dur
            wavs.append(y)
            print(f"{name:18s} {dur:6.2f}s  sim→{args.a}={s[args.a]:.3f} sim→{args.b}={s[args.b]:.3f}", flush=True)
        sf.write(str(outdir / "full-narration.wav"), np.concatenate(wavs), mx.sr)
        (outdir / "timeline.json").write_text(json.dumps(
            {"mode": args.mode, "base": args.base, "w": args.w, "a": f"{args.a}#{args.a_idx}", "b": f"{args.b}#{args.b_idx}",
             "total": round(cursor, 2), "sections": timeline}, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"整段旁白 -> {outdir}", flush=True)
        return 0

    if args.eval:
        rows = []
        print(f"\n{'mode':8s}{'w(A)':>6s}{'sim→A':>9s}{'sim→B':>9s}{'偏向A':>9s}  时长", flush=True)
        grid = (("embed", (1.0, 0.75, 0.5, 0.25, 0.1, 0.0)),) + ((("concat", (0.5,)),) if args.base == "a" else ())
        for mode, ws in grid:
            for w in ws:
                y = run(mode, w)
                s = mx.score(y, cents)
                lean = s[args.a] - s[args.b]
                name = f"{mode}_{args.base}_w{int(w*100):03d}.wav" if mode == "embed" else f"{mode}_w{int(w*100):03d}.wav"
                sf.write(str(MIX_OUT / name), y, mx.sr)
                rows.append({"mode": mode, "w": w, **s, "lean": lean, "dur": len(y) / mx.sr})
                print(f"{mode:8s}{w:6.2f}{s[args.a]:9.3f}{s[args.b]:9.3f}{lean:9.3f}  {len(y)/mx.sr:5.1f}s", flush=True)
        (MIX_OUT / "eval.json").write_text(json.dumps(rows, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"\n音频与 eval.json -> {MIX_OUT}", flush=True)
        return 0

    if args.ws:
        # 一次出多档：--ws=0.1,0.05,0,-0.1（负数 = 把嵌入推到 B 的另一侧，等于更像 B）
        for w in (float(v) for v in args.ws.split(",")):
            y = run(args.mode, w)
            s = mx.score(y, cents)
            tag = f"{'m' if w < 0 else 'p'}{abs(int(round(w * 100))):03d}"
            dest = MIX_OUT / f"{args.mode}_{args.base}_{tag}.wav"
            sf.write(str(dest), y, mx.sr)
            print(f"w={w:+.2f}  sim→{args.a}={s[args.a]:.3f}  sim→{args.b}={s[args.b]:.3f}  lean={s[args.a]-s[args.b]:+.3f}  -> {dest.name}", flush=True)
        return 0

    y = run(args.mode, args.w)
    s = mx.score(y, cents)
    out = Path(args.out) if args.out else MIX_OUT / f"{args.mode}_w{int(args.w*100):03d}.wav"
    out.parent.mkdir(parents=True, exist_ok=True)
    sf.write(str(out), y, mx.sr)
    print(f"sim→{args.a}={s[args.a]:.3f}  sim→{args.b}={s[args.b]:.3f}  {len(y)/mx.sr:.1f}s -> {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
