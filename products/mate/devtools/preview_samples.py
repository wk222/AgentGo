"""Sample files, and the scripted turn that makes and delivers them, for trying Mate's file preview against the real engine.

fake_llm.py plays these turns when the person's message contains "预览样例" (first batch) or "预览样例二" (second batch):
the engine itself writes a Word, an Excel and a PowerPoint file (so the previews are checked against what the engine
really produces) and delivers them with Markdown and CSV; the second batch delivers GBK text, HTML, JSON, PNG and PDF
that were written into the workspace's samples/ folder by --prepare. Open the task's "产物" tab afterwards and click
each one. Run the data folder in "open" governance mode (fake_llm.py --prepare <dir> --mode open) so the three writes
do not wait for approval. Only the standard library is used.
"""
import json
import os
import struct
import zlib

TRIGGER = "预览样例"

DOCX_MD = """# 第三季度运营周报

本周整体平稳，**销售额同比增长 12%**，华东区域增速最快；*西南区域*仍需补强。详见 [公司主页](https://example.com)。

## 一、本周亮点

- 旗舰版占比提升到 54%
  - 华东贡献 38%
  - 华南保持稳定
- 试点新的审批流程，交付周期缩短 2 天
- 客户满意度 96 分，较上月提升 3 分

## 二、下周计划

1. 完成西南区域的复盘会
2. 对齐四季度预算口径
3. 发布新版产品手册

## 三、区域数据

| 区域 | 销量 | 金额（万元） | 完成率 |
| --- | --- | --- | --- |
| 华东 | 120 | 426.0 | 96% |
| 华南 | 86 | 240.8 | 88% |
| 华北 | 64 | 227.2 | 104% |
| 西南 | 41 | 114.8 | 72% |

> 提醒：西南区域完成率低于 75%，需要在下周例会上专项讨论。

---

```
select region, sum(amount) from sales group by region;
```

<!-- pagebreak -->

## 附：数据口径

统计周期为周一至周日，金额含税，完成率以季度目标为基数。
"""

XLSX_ARGS = {
    "relative_path": "samples/预览-销售表.xlsx",
    "overwrite": True,
    "sheets": [
        {"name": "销售明细", "rows": [
            ["区域", "产品", "销量", "单价", "金额", "完成率"],
            ["华东", "旗舰版", 120, 35.5, "=C2*D2", 0.96],
            ["华南", "标准版", 86, 28, "=C3*D3", 0.88],
            ["华北", "旗舰版", 64, 35.5, "=C4*D4", 1.04],
            ["西南", "标准版", 41, 28, "=C5*D5", 0.72],
            ["合计", None, "=SUM(C2:C5)", None, "=SUM(E2:E5)", None],
        ]},
        {"name": "季度汇总", "rows": [
            ["季度", "收入（万元）"], ["Q1", 1280], ["Q2", 1460], ["Q3", 1685.5], ["全年（前三季）", "=SUM(B2:B4)"],
        ]},
    ],
}

PPTX_ARGS = {
    "relative_path": "samples/预览-季度汇报.pptx",
    "title": "第三季度经营汇报",
    "subtitle": "市场部 · 面向管理层",
    "author": "市场部",
    "date": "2026 年 10 月",
    "theme": "blue",
    "closing": "谢谢",
    "overwrite": True,
    "slides": [
        {"layout": "bullets", "title": "三季度销售同比增长 12%，华东增速最快", "notes": "先讲结论，再讲区域差异。",
         "bullets": ["**销售额** 1685 万元，同比 +12%", "华东贡献 38%，增速居首", "- 旗舰版占比提升到 54%",
                     "试点新审批流程，交付周期缩短 2 天", "风险：西南完成率仅 72%"]},
        {"layout": "chart", "title": "各区域销售额较上季度普遍上升",
         "chart": {"type": "column", "categories": ["华东", "华南", "华北", "西南"], "unit": "万元",
                   "series": [{"name": "Q2", "values": [420, 310, 280, 190]}, {"name": "Q3", "values": [478, 352, 298, 215]}]},
         "takeaway": ["华东继续领先", "西南需要补强"]},
        {"layout": "stats", "title": "关键指标都在目标线上方",
         "stats": [{"value": "1685 万", "label": "销售额", "note": "同比 +12%"}, {"value": "96%", "label": "完成率", "note": "较上月 +3pt"},
                   {"value": "2 天", "label": "交付周期缩短", "note": "新审批流程"}]},
        {"layout": "table", "title": "区域明细",
         "columns": ["区域", "销量", "金额（万元）", "完成率"],
         "rows": [["华东", 120, 426.0, "96%"], ["华南", 86, 240.8, "88%"], ["华北", 64, 227.2, "104%"], ["西南", 41, 114.8, "72%"]]},
        {"layout": "timeline", "title": "四季度分三步推进",
         "steps": [{"title": "10 月", "detail": "新流程试点启动"}, {"title": "11 月", "detail": "中期复盘，调整排期"},
                   {"title": "12 月", "detail": "全面推广并复盘"}]},
    ],
}

MARKDOWN = """# 项目说明

这是一份 **Markdown** 说明文档，用来看预览效果。

## 功能清单

- [x] 文档预览
- [x] 表格预览
- [ ] 演示文稿翻页

## 数据

| 模块 | 状态 | 负责人 |
| --- | --- | --- |
| 预览 | 进行中 | 小王 |
| 导出 | 待开始 | 小李 |

> 提示：引用块、`行内代码` 和链接 [示例](https://example.com) 都应该正常显示。

```python
def total(items):
    return sum(i.price * i.count for i in items)
```
"""

GBK_TEXT = "旧系统导出（GBK 编码）\n\n客户名称：华东分公司\n本月回款：128,500.00 元\n备注：这份文本不是 UTF-8，预览应当仍能正确显示中文。\n"
CSV = '姓名,部门,备注,入职日期\n张敏,市场部,"负责华东, 华南",2021-03-15\n李强,运营部,"说""好""的人",2020-07-01\n王芳,财务部,,2019-11-20\n'
JSON_TEXT = '{"项目":"Mate","版本":"0.1","成员":[{"姓名":"张敏","角色":"产品"},{"姓名":"李强","角色":"研发"}],"进度":0.72}'
HTML = """<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>周报页面</title>
<style>body{font-family:'Microsoft YaHei',sans-serif;margin:24px;color:#222}h1{color:#2456d6}table{border-collapse:collapse}
td,th{border:1px solid #ccc;padding:6px 12px}th{background:#f3f4f6}.ok{color:#1a9558}</style></head>
<body><h1>三季度周报（HTML）</h1><p>这是一个独立的 <b>HTML</b> 页面，在隔离的框架里显示。</p>
<table><tr><th>区域</th><th>完成率</th></tr><tr><td>华东</td><td class="ok">96%</td></tr><tr><td>西南</td><td>72%</td></tr></table>
<button onclick="this.textContent='脚本可以运行'">点我</button></body></html>
"""


def make_png(w=360, h=220):
    """A small RGB gradient, written without any imaging library."""
    rows = []
    for y in range(h):
        row = bytearray([0])
        for x in range(w):
            row += bytes((int(40 + 180 * x / w), int(90 + 120 * y / h), int(200 - 120 * x / w)))
        rows.append(bytes(row))

    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(b"".join(rows), 9)) + chunk(b"IEND", b""))


def make_pdf():
    """A one-page PDF in a standard font (so no Chinese): enough to see that the viewer draws a PDF."""
    stream = (b"BT /F1 28 Tf 72 760 Td (Mate preview sample PDF) Tj ET "
              b"BT /F1 14 Tf 72 720 Td (This page was written for trying the viewer.) Tj ET")
    objs = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
        b"<< /Length %d >>\nstream\n" % len(stream) + stream + b"\nendstream",
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    out = bytearray(b"%PDF-1.4\n")
    offsets = []
    for i, body in enumerate(objs, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n" % i + body + b"\nendobj\n"
    xref = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objs) + 1)
    for off in offsets:
        out += b"%010d 00000 n \n" % off
    out += b"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(objs) + 1, xref)
    return bytes(out)


# (path in the workspace, title shown on the card, bytes). The engine's loop guard stops a sixth deliver_file call in one
# run, so the files go out in two turns of five: ASSETS[:2] with the Office files, ASSETS[2:] in the second turn.
ASSETS = [
    ("samples/预览-说明.md", "项目说明", MARKDOWN.encode("utf-8")),
    ("samples/预览-人员.csv", "人员名单", CSV.encode("utf-8")),
    ("samples/预览-旧系统导出.txt", "旧系统导出（GBK）", GBK_TEXT.encode("gbk")),
    ("samples/预览-页面.html", "周报页面", HTML.encode("utf-8")),
    ("samples/预览-配置.json", "配置", JSON_TEXT.encode("utf-8")),
    ("samples/预览-渐变.png", "示意图", make_png()),
    ("samples/预览-手册.pdf", "产品手册", make_pdf()),
]


def make_zip():
    """A small archive: nothing in the preview handles it, so the panel should offer a download."""
    import io
    import zipfile
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("readme.txt", "sample archive\n")
    return buf.getvalue()


# Third turn: past the size limit, a kind with no viewer, and a Word file that is not one (the viewer must say so).
EDGE_ASSETS = [
    ("samples/预览-大日志.txt", "超大日志", "".join("第 %06d 行：这是一段用来撑大文件的日志文字。\n" % i for i in range(40000)).encode("utf-8")),
    ("samples/预览-资料包.zip", "资料包", make_zip()),
    ("samples/预览-损坏.docx", "损坏的文档", b"this is not a zip, so it is not a Word file"),
]


def deliver(path, title):
    return ("deliver_file", {"path": path, "title": title})


# One tool call per round; the Office files are written by the engine first, then delivered with the first two assets.
TURN_ONE = (
    [("tool_search", {"query": "deliver_file"}),
     ("create_docx", {"relative_path": "samples/预览-周报.docx", "title": "第三季度运营周报", "markdown": DOCX_MD, "overwrite": True}),
     ("create_xlsx", XLSX_ARGS),
     ("create_pptx", PPTX_ARGS),
     deliver("samples/预览-周报.docx", "运营周报"),
     deliver("samples/预览-销售表.xlsx", "销售表"),
     deliver("samples/预览-季度汇报.pptx", "季度汇报")]
    + [deliver(p, t) for p, t, _ in ASSETS[:2]]
)
TURN_TWO = [("tool_search", {"query": "deliver_file"})] + [deliver(p, t) for p, t, _ in ASSETS[2:]]
TURN_THREE = [("tool_search", {"query": "deliver_file"})] + [deliver(p, t) for p, t, _ in EDGE_ASSETS]

FINAL_ONE = ("第一批样例交付好了：Word、Excel、PowerPoint 三个文件由引擎生成，另有 Markdown 和 CSV。"
             "在右侧「产物」里点开任意一个就能预览；再发「预览样例二」拿网页、图片、PDF 等其余样例。")
FINAL_TWO = "第二批样例交付好了：GBK 文本、网页、JSON、图片和 PDF。在右侧「产物」里点开就能预览；「预览样例三」是几种预览不了的边界情况。"
FINAL_THREE = "第三批交付好了：超过大小上限的文本、没有预览器的压缩包、打不开的 Word 文件。点开看看提示是否清楚。"


def pick(text):
    """The scripted turn for what the person typed, as (calls, closing line); None when it is not a sample request."""
    if TRIGGER + "三" in text:
        return TURN_THREE, FINAL_THREE
    if TRIGGER + "二" in text:
        return TURN_TWO, FINAL_TWO
    if TRIGGER in text:
        return TURN_ONE, FINAL_ONE
    return None


def write_assets(workspace):
    """The files of ASSETS and EDGE_ASSETS, under the workspace (the three Office files are written by the engine during the turn)."""
    for rel, _title, data in ASSETS + EDGE_ASSETS:
        path = os.path.join(workspace, *rel.split("/"))
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(data)


def person_text(messages, index):
    """What the person typed in message `index` (the content is a string or a list of parts)."""
    if index < 0:
        return ""
    c = messages[index].get("content")
    return c if isinstance(c, str) else "".join(p.get("text", "") for p in (c or []) if isinstance(p, dict))


if __name__ == "__main__":
    print(json.dumps({"files": [a[0] for a in ASSETS + EDGE_ASSETS], "rounds": [len(TURN_ONE), len(TURN_TWO), len(TURN_THREE)]},
                     ensure_ascii=False))
