"""从 ModelScope 下载 Fun-CosyVoice3-0.5B-2512 到 E 盘（不放 C 盘）。"""
import os
import sys

DEST = r"E:\tmp\cosy_models\Fun-CosyVoice3-0.5B-2512"
os.environ.setdefault("MODELSCOPE_CACHE", r"E:\tmp\ms_cache")

from modelscope import snapshot_download  # noqa: E402

p = snapshot_download("FunAudioLLM/Fun-CosyVoice3-0.5B-2512", local_dir=DEST)
print("DONE", p)
sys.exit(0)
