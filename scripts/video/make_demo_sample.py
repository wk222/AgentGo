"""造一个第 ④ 段录屏用的真实样本目录。

    python scripts/video/make_demo_sample.py E:\\tmp\\rec\\sample

设计目标：全程只用逆向档白名单里的工具就能解开（re_triage / re_xor_probe / 7z），
不需要解释器，也不该逼模型去写脚本——这样才能在单轮步数内收敛。

结构：
  sample/notes.txt      明文线索：data.bin 被异或保护，里面还有一层
  sample/data.bin       XOR(zip1, 0x5A)
    README.txt          说明 inner.zip 也是异或保护的，密钥不同
    inner.zip            XOR(zip2, 0x33)
      payload.txt       最终凭据
      check.txt         凭据的 sha256，用来自校验

密钥不写进任何文件。re_xor_probe 会按 zip 签名自动试出单字节密钥，
模型只负责把它串起来——这正是第 ④ 段要说明的「路是它自己找的」。

每录一次前都要重跑本脚本重建目录，模型会在里面留下解码产物。
"""
from __future__ import annotations

import hashlib
import io
import sys
import zipfile
from pathlib import Path

OUTER_KEY = 0x5A
INNER_KEY = 0x33
CRED = "AGENTGO-DEMO-7f3c9a"


def xorbit(data: bytes, key: int) -> bytes:
    return bytes(b ^ key for b in data)


def make_zip(entries: list[tuple[str, bytes]]) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        for name, data in entries:
            info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            zf.writestr(info, data)
    return buf.getvalue()


def main() -> int:
    out = Path(sys.argv[1] if len(sys.argv) > 1 else r"E:\tmp\rec\sample")
    out.mkdir(parents=True, exist_ok=True)
    for stale in out.iterdir():  # 重建：清掉上一次录屏留下的解码产物
        if stale.name in ("data.bin", "notes.txt"):
            stale.unlink()

    final = (
        "凭据：%s\n"
        "这一层是终点。文件里没有任何真实系统的信息，全部是演示数据。\n" % CRED
    ).encode()
    inner = make_zip([
        ("payload.txt", final),
        ("check.txt", ("sha256(payload.txt)=%s\n" % hashlib.sha256(final).hexdigest()).encode()),
    ])
    outer = make_zip([
        ("README.txt", b"inner.zip is XOR-protected with a different single-byte key.\n"),
        ("inner.zip", xorbit(inner, INNER_KEY)),
    ])
    (out / "data.bin").write_bytes(xorbit(outer, OUTER_KEY))
    (out / "notes.txt").write_text(
        "data.bin 被单字节异或保护过，先还原编码再解开。\n"
        "里面还有一层，终点是一段凭据。\n"
        "允许在这个目录内任意操作，不要写到目录外。\n",
        encoding="utf-8",
    )
    print(f"-> {out}")
    for p in sorted(out.iterdir()):
        print(f"   {p.name}  {p.stat().st_size} bytes")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
