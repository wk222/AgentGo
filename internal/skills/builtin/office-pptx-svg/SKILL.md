# office-pptx-svg

要做的 PPT 页标准版式画不出来（流程图、架构图、关系图、带图标的信息卡片）时读本技能：怎样在 `create_pptx` 的 `svg` 版式里写一个受限的 SVG，它会变成 PowerPoint 里能直接编辑的形状。其余版式、主题和生成后的检查流程见 `office-pptx`。

标准版式画不出来的页（流程图、架构图、关系图、自定义信息卡片）用 `layout: "svg"`，在 `svg` 字段里写**一个**受限的 SVG。工具把它转成 PowerPoint 里能直接编辑的形状、文字和曲线，不是图片。能用标准版式的不要用 `svg`，标准版式更稳。`svg` 页和其他版式可以混排，封面和结束页仍由工具生成。

画布固定为 `viewBox="0 0 1280 720"`（16:9，单位是像素）。

| 可以用 | 说明 |
| --- | --- |
| `rect`、`circle`、`ellipse` | `rect` 的 `rx` 是圆角；第一个画、铺满整页的 `rect` 会成为页面背景 |
| `line`、`polyline`、`polygon`、`path` | `path` 支持 M L H V C S Q T A Z，大小写都行，含圆弧 |
| `text`、`tspan` | 文字**不会自动换行**：一行写一个 `tspan`，并给 `x`、`y`（y 是文字基线）；`text-anchor` 取 `start`、`middle`、`end` |
| `g` | 分组，可带 `transform`（translate、scale、rotate、matrix）；带 `id` 的 `g` 在 PowerPoint 里是一个组，可整体移动 |
| `image` | `href` 是工作区里的 png/jpg 相对路径，要写 `x`、`y`、`width`、`height` |
| `linearGradient`、`radialGradient` | 写在 `defs` 里，用 `fill="url(#名字)"`，2 到 10 个 `stop` |
| `filter` 加 `feDropShadow` | 给形状加阴影：`filter="url(#名字)"` |
| `marker` | 只当"箭头"用：`line`、`path` 上写 `marker-end="url(#名字)"`，线尾画三角箭头 |

可用的样式属性：`fill`、`stroke`（及 `-width`、`-dasharray`、`-linecap`、`-linejoin`、`-opacity`）、`opacity`、`fill-opacity`、`font-size`、`font-weight`、`font-family`、`font-style`、`text-decoration`、`letter-spacing`、`text-anchor`、`dominant-baseline`，写成属性或 `style="..."` 都行。

不能用（会被拒绝，并列出位置）：`style` 标签和 class、`use`、`symbol`、`clipPath`、`mask`、`pattern`、`foreignObject`、其他滤镜、动画、脚本、外链图片；用基本形状拼。

写法要点：

- **颜色用主题色名**：`primary`、`secondary`、`accent`、`surface`、`text`、`muted`、`line`、`soft`、`chart1` 到 `chart6`，和其他页配色一致，换 `theme` 也跟着变。也可以写 `#rrggbb`。
- 页面标题那一行的 `text` 写 `id="title"`（36 到 40 px、粗体，基线约 y=72，左边距 64）：它会成为这页的标题，大纲和导航里才看得到。
- 正文不小于 18 px，注释不小于 14 px；小于约 13.4 px（10 pt）`inspect_pptx` 会报告。
- 自己估文字宽度：汉字约一个字号宽，英文数字约 0.55 个字号；长句拆成多个 `tspan`，行距取字号的 1.4 到 1.6 倍，别超出所在的框。
- 版面留白：左右边距 64，元素间距不小于 24，同一排的卡片等宽等高、对齐。一页形状不超过约 80 个。
- 阴影、渐变要克制，一页只用一两种强调色；对比几个对象时别给每个配一种颜色。
- 色块上的字要看得清：文字与底色的对比度不低于 4.5:1（18 pt 以上或 14 pt 粗体不低于 3:1）。白字不要放在橙、黄、浅青、浅蓝底上，这些底用 `text` 深色字；`soft` 浅色字只放在 `primary` 这类深底上。没守住时工具会把字色改成可读的深色或白色，并列在返回的 `adjusted` 里。深色底（纯黑、深蓝、渐变）上的浅字没问题；渐变上的字按它所在位置最差的一处算，半透明色块上的字按色块下面的底色算；字横跨渐变的深浅两端时没有一种字色读得清，会列在 `warnings`，给字垫一块纯色底板。全稿色相不超过 4 种（灰不算）。
- 不要在卡片左侧或顶部画细色条、标题左边画小竖条：层级用底色、字重和字号区分。
- 相邻的内容页换一种版式，不要每页都是"色块 + 粗体小标题 + 说明"。
- 封面要有视觉锚点（大色块、几何构成、巨号数字或主图），不要只有标题和副标题。

一个流程页的写法（`svg` 字段的内容）：

```
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 720">
  <defs><marker id="arrow"><path d="M0 0 L8 4 L0 8 z"/></marker></defs>
  <rect width="1280" height="720" fill="surface"/>
  <text id="title" x="64" y="72" font-size="38" font-weight="bold" fill="primary">故障从发现到闭环只要四步</text>
  <g id="step1">
    <rect x="64" y="240" width="256" height="160" rx="14" fill="primary"/>
    <text x="192" y="310" font-size="28" font-weight="bold" fill="#FFFFFF" text-anchor="middle">1 发现</text>
    <text font-size="18" fill="soft" text-anchor="middle"><tspan x="192" y="352">告警自动派单</tspan></text>
  </g>
  <line x1="320" y1="320" x2="384" y2="320" stroke="muted" stroke-width="3" marker-end="url(#arrow)"/>
</svg>
```

被拒绝时，按返回的问题列表逐条修改，再把这一页的 `svg` 整页重发，不要只发改动的片段。生成后同样要用 `inspect_pptx` 检查。
