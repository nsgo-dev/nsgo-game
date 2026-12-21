---
title: text
description: 在游戏视图中绘制位图字体、SDF 字体和平台文字。
group: 核心概念
order: 32
---

`game/text` 通过 `sprite.Batch` 绘制 AngelCode BMFont 位图字体（支持字距调整、自动换行和对齐），绘制在屏幕上或 3D 世界空间中任何尺寸都保持清晰的有向距离场字体，并通过 `core.Drawing.FillText` 绘制平台矢量文本。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/text"
```

## 位图字体（AngelCode BMFont）

`LoadBMFont` 和 `LoadBMFontImage` 支持解析 **纯文本** 和 **XML** 两种格式的 AngelCode BMFont `.fnt` 文件，为每张纹理页构建一个 `*sprite.Atlas` 并索引字形度量与字距对。`game assets` 可以用字体目标从 TrueType 或 OpenType 文件、或从 PNG 字形图片目录（如记分数字、伤害数字）烘焙出这样的字体（见[命令行](cli.md#assets)）：

```go
//go:embed resources/pixel.fnt
var pixelFNT []byte

// 单页字体快捷方式：
font, err := text.LoadBMFontImage(core.Src("asset:pixel_0.png"), pixelFNT)
if err != nil {
	return err
}

// 多页字体：
multiFont, err := text.LoadBMFont(multiFNT, func(id int, file string) core.ImageSource {
	return core.Src("asset:fonts/" + file)
})
```

### 绘制、换行与对齐

在 `core.Canvas.Draw` 中调用 `font.Draw(d, s, x, y, opts)` 绘制位图文字：

```go
font.Draw(d, "PRESS START TO CONTINUE", 160, 120, text.Options{
	MaxWidth:    200,
	Align:       text.AlignCenter,
	Scale:       1,
	Alpha:       0.95,
	LineSpacing: 2,
	Z:           10,
})
```

`Options` 字段（零值表示左对齐、缩放为 `1`、完全不透明且不换行）：

| 字段 | 行为 |
| --- | --- |
| `MaxWidth` | 大于 `0` 时按 `MaxWidth` 点自动换行，并将 `AlignCenter`/`AlignRight`/`AlignStart`/`AlignEnd`/`AlignJustify` 对齐在 `[x, x+MaxWidth]` 内；`<= 0` 时不换行，直接相对 `x` 对齐（以 `x` 为中心或右边缘）。 |
| `MaxHeight`、`FitToBox`、`MinScale` | 开启 `FitToBox` 且设置了 `MaxWidth > 0` 或 `MaxHeight > 0` 时，在 `[MinScale, Scale]` 范围内确定性二分缩小溢出文本以适配盒框，在 `MinScale` 处仍溢出时回退到 `Overrun`（`MinScale <= 0` 默认为 `Scale` 的 10%）。 |
| `Align` | `AlignLeft`（默认）、`AlignCenter`、`AlignRight`、`AlignStart`（LTR 左对齐、RTL 右对齐）、`AlignEnd`（LTR 右对齐、RTL 左对齐）或 `AlignJustify`（非末行自动换行通过空格或无空格中日韩字间空隙两端对齐，段落末行与单行保持 `AlignStart`）。 |
| `TabWidth`、`TabStops` | 将 `'\t'` 对齐到下一个显式 `TabStops` 位置或固定间隔 `TabWidth` 的倍数（默认四倍空格宽），在测量、换行、布局和绘制间保持一致。 |
| `Gradient` | 可选 `*TextGradient`（`VerticalGradient`、`HorizontalGradient`、`LinearGradient`），在整个文本块或按行（`PerLine`）绘制多色标线性渐变填充。 |
| `WritingMode` | `WritingHorizontal`（默认）或 `WritingVerticalRL`（传统中日韩竖排：列内自上而下、列间自右向左，按 `MaxHeight` 折列并使用竖排标点形式或顺时针旋转 90°）。 |
| `Scale` | 缩放字形位置与尺寸（`0` 表示 `1`，负值不绘制）。 |
| `Alpha` | 不透明度 `[0, 1]`（`0` 表示 `1`，负值不绘制）。 |
| `LineSpacing` | 行间额外垂直间距，单位为点。 |
| `Z` | 传递给底层 `sprite.Batch` 中每个字形精灵的 Z 顺序。 |

### 测量与自定义字形效果

使用 `font.Measure(s, opts)` 计算对话框或布局包围盒尺寸，使用 `font.Kerning(a, b)` 查询字距微调，使用 `font.Layout(s, x, y, opts)` 获取精确的 `[]GlyphPlacement` 以实现打字机逐字显示或波浪文字等自定义效果：

```go
size := font.Measure(dialogue, text.Options{MaxWidth: 220})
placements := font.Layout(dialogue, boxX, boxY, text.Options{MaxWidth: 220})
for i, g := range placements {
	if i >= visibleChars {
		break
	}
	_ = g // g.Rune, g.Glyph, g.X, g.Y, g.W, g.H, g.Line
}
```

### 报告缺失字形

当 `Draw`、`Layout`、`Measure` 或富文本布局遇到字体没有字形的字符时，会跳过该字符。在调试构建中（除 `-tags release` 外的所有构建），调用 `text.SetLogMissingGlyphs(true)` 会对每个字体中每个缺失字符仅记录一次日志，也可用 `text.SetMissingGlyphLogger(fn)` 安装自定义回调。在 `-tags release` 构建下，这两个函数都会编译为空操作（`text.LogMissingGlyphsEnabled()` 返回 `false`）。如需直接检查覆盖率，可调用 `font.MissingRunes(s)`（或 `sdfFont.MissingRunes(s)`），返回 `s` 中字体缺少的、已排序去重的非控制字符。

对于本地化位图字体，可在 `game.yaml` 的字体目标上配置 `charsFrom` 与 `charsFile`，让 `go tool game assets` 自动从字符串表收集要烘焙的字符，并由 `go tool game check` 报告无法绘制的本地化文案（见[命令行](cli.md#assets)）。

## 有向距离场字体

位图字体只在生成时的尺寸下清晰，放大后边缘就会模糊。`SDFFont` 保存的是距离场（每个图集像素到字形轮廓的距离），每个字形都按绘制时的尺寸从距离场解析出来，所以任何尺寸下边缘都只有一个像素宽：适合会缩放的文字、3D 世界中的标签，以及飞向镜头的伤害数字。

`LoadSDFFont` 和 `LoadSDFFontImage` 按常用生成工具的原样输出读取，不需要转换：

- [msdf-atlas-gen](https://github.com/Chlumsky/msdf-atlas-gen) 的 JSON（`-json`，并用 `-charset` 让字形以码点命名）；
- 带 `distanceField` 记录的 AngelCode BMFont 纯文本、XML 或 JSON，即 [msdf-bmfont-xml](https://github.com/soimy/msdf-bmfont-xml) 的输出。

距离场类型（`sdf`、`psdf`、`msdf` 或 `mtsdf`）、距离范围，以及 msdf-atlas-gen 的范围中点（`distanceRangeMiddle`，用于非对称的 `-apxrange`）和图集的 `yOrigin`（`bottom` 或 `top` 均可）都取自文件。多通道距离场能保持拐角锐利；`mtsdf` 图集还能让描边拥有圆角。加载器从解码后的页面图像中读出距离，因此接收的是 `image.Image` 而不是 `core.ImageSource`：

```go
//go:embed fonts/title.json fonts/title.png
var fontFiles embed.FS

data, _ := fontFiles.ReadFile("fonts/title.json")
pngData, _ := fontFiles.ReadFile("fonts/title.png")
img, err := png.Decode(bytes.NewReader(pngData))
if err != nil {
	return err
}
font, err := text.LoadSDFFontImage(img, data)
```

`font.Draw(d, s, x, y, opts)`、`font.Measure` 和 `font.Layout` 的用法与位图字体相同，选项为 `SDFOptions`：

| 字段 | 行为 |
| --- | --- |
| `Size` | em 尺寸，单位为点（`0` 表示字体自身的 `Size`，即图集中一个 em 的像素数）。 |
| `MaxWidth`、`Align` | 换行与对齐，与 `Options` 相同。 |
| `LineSpacing` | 行间额外间距，单位为 em。 |
| `Color` | 填充颜色（`0` 表示不透明白色）。 |
| `Alpha` | 不透明度（`0` 表示 `1`，负值不绘制）。它在绘制时应用，所以渐隐的标签会复用已解析的字形。 |
| `Outline`、`OutlineColor` | 每个字形的描边，宽度单位为 em，最多到距离场覆盖的范围（`DistanceRange/2 - DistanceRangeMiddle` 个图集像素）。 |
| `PixelScale` | 每个点覆盖的设备像素数，使字形按屏幕密度解析（`0` 表示 `1`）。 |

NSGo 的 `core.Drawing` 没有逐次绘制的着色器，因此阈值处理在 CPU 上进行：每个字形按尺寸档位（相差 2% 以内的尺寸共用一档）和颜色解析一次，存入以 `SDFFont.CacheBytes` 为上限的缓存（默认 16 MiB，可用 `CachedGlyphs` 查看、`ClearCache` 清空），再作为图像绘制。单个字形图像每边最多 1024 像素。字体的导出字段（度量、字形、字距和距离场设置）每次调用都会重新读取，所以加载后可以修改；修改字形或距离场设置后，相关字形会重新解析。`SDFFont` 不能并发使用，请在画布的 `Draw` 中使用它绘制。

`GenerateSDF` 将确定性的 alpha 掩码转换为单通道有符号距离场，可用于生成字体图集。距离范围显式指定，输出字节在多次运行间保持稳定。

### 运行时动态 TTF/OTF SDF 字体（`DynamicSDFFont`）

当需要在不提前离线烘焙全部字形的情况下显示中日韩文字、阿拉伯文或玩家输入的动态文本时，使用 `NewDynamicSDFFont(fontData, cfg)` 以纯 Go 按需将 TrueType/OpenType 字形光栅化到有界的正方形 SDF 图集页中：

```go
df, err := text.NewDynamicSDFFont(ttfBytes, text.DynamicSDFConfig{
	GlyphSize: 48,
	Spread:    8,
	PageSize:  512,
	MaxPages:  4,
	Fallbacks: [][]byte{cjkTTFBytes},
})
if err != nil {
	return err
}
df.Draw(d, "Score: 1200 中文", 24, 24, text.SDFOptions{Size: 28, Color: core.RGB(0xffffff)})
```

- **按需扩展、字距与连写**：`Measure`、`Layout`、`Draw`、`LayoutWorld`、`DrawWorld`、`AppendWorldQuads` 以及富文本布局/绘制会按需光栅化缺失字符，懒查询并缓存 `sfnt.Font.Kern` 字距对；主字体缺少字符时按顺序回退到 `Fallbacks` / `AddFallback`（也可开启 `FallbackNotdef` 使用 `.notdef`），并为共用的阿拉伯文/RTL 塑形器预填充阿拉伯文表现形式与 lam-alef 合字。
- **有界 LRU 淘汰与页版本号**：字形通过确定性货架打包器排入正方形页面，最多增长至 `MaxPages`；写满后淘汰并重置最近最少使用的页面，递增其 `PageRevision` 与 `PageImageSource` 的 `Version`，被淘汰的字符在下次使用时无缝重新光栅化。
- **共享 `*SDFFont` 视图与并发安全**：`DynamicSDFFont` 支持多协程并发调用；`df.SDFFont()` 返回由 `df` 驱动的 `*SDFFont`，可直接用于 `RichOptions` 和 `scenemodel.Label3D`。`render3d.GPUSDFTextAtlas` 只上传页面的一份快照，因此创建前先用 `EnsureString` 预热文字，并在 `PageRevision` 变化或 `PageCount` 增加时重新创建图集。

## 3D 世界空间中的文字

`font.DrawWorld(d, view, viewport, t)` 通过 `text.WorldView` 把 `WorldText` 绘制到画布中，`viewport` 是相机视图在画布中的范围（单位为点，与 `render3d.ProjectSegment` 相同）。`WorldView` 携带相机的视图投影矩阵、投影矩阵、位置、朝向以及是否为正交投影，因此 `text` 不链接任何 3D 包；`render3d.TextView(cam)` 由 `scene3d.Camera` 构造它：

```go
view := render3d.TextView(cam)

// 朝向镜头、随距离缩小的伤害数字。
font.DrawWorld(d, view, viewport, text.WorldText{
	Text:    "128",
	Pos:     enemy.Pos.Add(math3d.Vec3{Y: 2}),
	Size:    0.5, // 每 em 的世界单位
	AnchorX: 0.5, AnchorY: 1, // 底边中点位于 Pos
	Options: text.SDFOptions{Color: core.RGB(0xffd23f), Outline: 0.08, OutlineColor: core.RGB(0x000000), Alpha: fade, PixelScale: 2},
})

// 固定在墙上、只能从正面阅读的标牌。
font.DrawWorld(d, view, viewport, text.WorldText{
	Text:         "ARMORY",
	Pos:          math3d.Vec3{X: 4, Y: 3},
	Facing:       text.FacingFixed,
	Rot:          math3d.QuatFromAxisAngle(math3d.Vec3Up(), -math.Pi/2),
	Size:         0.6,
	CullBackFace: true,
})
```

| 字段 | 行为 |
| --- | --- |
| `Facing` | `FacingBillboard`（默认）让文字朝向镜头，并在屏幕上保持直立。`FacingFixed` 把文字放在 `Rot` 决定的平面内：行沿 `Rot` 的 +X，字形朝 +Y 竖立，从 +Z 一侧阅读（零值 `Quat` 视为单位旋转）。 |
| `Size` | em 尺寸，单位为世界单位，所以文字随距离缩小。 |
| `ScreenSize` | 对广告牌文字，在任何距离下一个 em 都是这么多点，取代 `Size`。 |
| `AnchorX`、`AnchorY` | 文字包围盒中位于 `Pos` 的点，以从左上角起的比例表示。 |
| `CullBackFace` | 从背面看固定文字时不绘制；不设置时绘制为镜像。 |
| `Options` | 颜色、描边、对齐、不透明度与像素密度；`MaxWidth` 以世界单位计（设置 `ScreenSize` 时以点计），`Size` 被忽略。 |

广告牌文字的锚点在镜头后方或远裁剪面之外时整体隐藏。固定文字按字形逐个隐藏，所以镜头站在长标牌旁边时，视野内的字形仍会绘制。每个固定字形都用在其中心最接近透视的仿射变换绘制，并且每个字形都按它在屏幕上覆盖的比例解析，所以文字从近到远都保持清晰。

要在 2D 叠层中从后往前绘制互相重叠的标签，先用 `font.LayoutWorld` 布局每个标签，按 `Depth` 从大到小排序 `WorldLayout`，再用 `font.DrawLayout` 绘制。`Depth` 取锚点的深度；固定文字的锚点在镜头后方或远裁剪面之外时，取其可见字形中心深度的平均值。

需要与 3D 场景深度缓冲协同绘制（例如被墙体正确遮挡）时，调用 `font.AppendWorldQuads(dst, view, t)` 输出 `WorldQuad` 记录（包含每个字形的锚点、尺寸、相对枢轴、图集 UV 矩形、填充色、描边色、归一化描边宽度、投影、朝向与 `FixedSize` 标志），并通过 `font.PageCount`、`font.PageSize`、`font.PageImage` 将距离场图集页上传到 `render3d.GPUSDFTextAtlas` 与 `render3d.GPUSDFTextBatch`（或直接使用 `render3d.Label3D`）。原有的 `DrawWorld` 仍保留用于 2D 叠层。

## 使用 DrawPlatform 绘制平台文本

需要在游戏画布内绘制多语言文案、中日韩文字或清晰矢量标签时，使用 `DrawPlatform` 和 `MeasurePlatform`。它们通过 `core.Drawing.FillText` 在当前画布变换栈下绘制（可随 `screen.Viewport` 或 `tilemap.Camera` 自动缩放），并用 `Save`/`Restore` 隔离画笔状态：

```go
style := text.PlatformStyle{
	Font:        core.Font{Size: 14, Weight: core.FontWeightBold},
	Color:       core.RGB(0xf8fafc),
	Align:       text.AlignCenter,
	MaxWidth:    240,
	LineSpacing: 4,
}

boxSize := text.MeasurePlatform(d, "Victory! 胜利！", style)
text.DrawPlatform(d, "Victory! 胜利！", 40, 24, style)
_ = boxSize
```

`PlatformStyle` 支持 `Font`、`Color`（`0` 表示沿用画布当前填充色）、`Alpha`（`0` 表示 `1`）、`Align`、`Baseline`（默认 `core.BaselineAlphabetic`）、`MaxWidth`、`LineHeight`（`<= 0` 时使用 `d.TextMetrics` 测量的行高）、`LineSpacing`、`LineHeightScale`（行高的倍数；使用 `core.BaselineTop` 时，增加的高度一半放在每行上方）以及 `LetterSpacing`（相邻字素簇之间的点数，随 `FitToBox` 缩放，不作用于制表位两侧以及阿拉伯文等连写文字中相连的字母；`LetterSpacingGaps(line)` 返回它加宽的间隙数，供自定义测量函数保持一致）。

## 富文本、字素簇与 RTL

富文本布局和打字机显示会把 Unicode 扩展字素簇视为一个可见单位。组合标记、emoji 修饰符、旗帜和 ZWJ emoji 会与基字符保持在一起。自定义逐字显示或动画代码可以使用 `GraphemeClusters` 获取相同的分段结果。

`RichOptions.Direction`（以及 `Options.Direction`、`SDFOptions.Direction`、`PlatformStyle.Direction`）可设为 `DirectionLTR`、`DirectionRTL` 或默认的 `DirectionAuto`（按 UAX #9 规则 P2/P3 从每段第一个强方向字符决定该段的基方向，使自动换行后的续行保持段落方向）。各行按逻辑顺序换行，并保持自上而下的行序；之后再按 Unicode 双向规则逐行重排，同时保留稳定的字素簇索引，供打字机显示限制和逐簇效果使用。使用 `AlignStart` 与 `AlignEnd` 可让每行按所属段落的基方向对齐起止边（LTR 为左/右，RTL 为右/左）。

`LayoutRichPlatform` 与 `DrawRichPlatform` 会把整段文本运行交给平台：每行中字体相同、双向层级相同的字素簇按逻辑顺序组成一段，由平台完成阿拉伯字母连写、天城文与泰文音节组合以及 emoji 序列绘制。只有颜色或效果变化时才会拆分文本运行；带 `[wave]`、`[shake]` 等逐字效果的字素簇单独绘制，并在与相邻字母相连的一侧加零宽连接符（ZWJ），让阿拉伯字母在移动时仍保持连写字形。平台布局中的每个 `RichPlacement` 对应一个字素簇，`Text` 字段保存该字素簇，位置由文本运行的逻辑前缀测量得出；位图与 SDF 布局逐字形绘制，仍是每个字符一个放置项。打字机按逻辑顺序显示字素簇，因此从右向左的行会从右侧开始出现。

`LayoutRichSDF` 与 `DrawRichSDF` 支持使用离线烘焙的 `*SDFFont` 或 `*DynamicSDFFont` 的 `df.SDFFont()` 布局并绘制富文本。配置 `RichOptions.SDFFont`（以及可选的 `SDFBoldFont`、`SDFItalicFont`、`SDFBoldItalicFont`、`SDFSize` 和 `SDFPixelScale`）后，`MeasureRich`、`DrawRich` 与 `Typewriter.Draw`（或 `Typewriter.DrawSDF`）在位图 `*Font` 为空时也会直接以 SDF 字体渲染 `[color]`、`[scale]`、`[b]`、`[i]`、`[outline]`、`[shadow]`、`[wave]`、`[shake]` 和 `[icon]`。

位图与 SDF 字体每个字符绘制一个字形，因此通过 Unicode 为阿拉伯字母编码的表现形式（阿拉伯文表现形式-A 与 -B）完成连写。`Draw`、`Layout`、`Measure` 与 `LayoutRich` 在对换行后的每一行排序之前，把每个阿拉伯字母替换为它的独立、词尾、词首或词中形式，并把 lam 后接 alef 替换为二者的合字，前提是字体有这些字形；此时放置项的 `Rune` 是该表现形式，合字放在 lam 的显示序号上，alef 的序号没有放置项。字母之间的附加符号不会打断连写，字母会跨越 `[color]` 等标签相连，一行最后一个字母不与下一行相连。字体缺少某个字母的词尾、词首或词中形式时，该字母照旧绘制，并且不与两侧相连。字符中包含阿拉伯字母时，`go tool game assets` 会把这些表现形式一并烘焙进字体（见[命令行](cli.md#assets)）；预烘焙的 SDF 字体请把 `text.ArabicPresentationForms(chars)` 列出的表现形式加入生成工具的字符集（`DynamicSDFFont` 会按需光栅化它们）。天城文、泰文等需要音节塑形的文字仍只有平台文本能正确绘制。

## 文本效果

`TextEffects` 是位图字体（`Options.Effects`）、有向距离场字体（`SDFOptions.Effects`）、平台文本（`PlatformStyle.Effects`）与富文本（`RichOptions.Effects`、`RichStyle.Effects`）共享的样式值：

- `Outline`（单位：点）与 `OutlineColor` 为每个字形绘制描边。位图字体按字形和描边半径缓存描边轮廓，文本未变化时每帧零分配绘制；平台文本在 `FillText` 之前通过 `core.Drawing.StrokeText` 与圆角连接绘制描边；`SDFFont` 在 `SDFOptions.Outline` 为 0 时将 `Effects.Outline` 由点换算为 em。
- `Shadow`（偏移量，单位：点）、`ShadowColor` 与 `ShadowBlur`（仅平台文本生效；位图与 SDF 阴影为硬阴影）在文字后方绘制投影。
- `Underline` 与 `Strike` 按字体的基线、上升部与下降部度量位置绘制下划线和删除线。

富文本标记通过内联标签支持同样的效果：

- `[outline=2 color=#000]...[/outline]` — 描边宽度（点）与可选 CSS/十六进制颜色（默认黑色）。
- `[shadow=1,1 color=#0008]...[/shadow]` — 阴影偏移 `dx,dy`（点）、可选 `color` 与可选 `blur` 模糊半径。
- `[u]...[/u]` — 下划线。
- `[s]...[/s]` — 删除线。

格式错误、未知或未闭合的标签会被拒绝作为标记，并按原样回退为纯文本输出。

## 换行、Unicode 断行与溢出截断

位图字体（`Options`）、有向距离场字体（`SDFOptions`）、平台文本（`PlatformStyle`）与富文本（`RichOptions`）共享基于 `github.com/go-text/typesetting/segmenter` 的 Unicode UAX #14 断行布局：

- **`Wrap`（换行模式）**：`WrapWordSmart`（`MaxWidth > 0` 时的默认行为）按 UAX #14 断点换行，仅当单个不可分词超出 `MaxWidth` 时按扩展字素簇拆分；`WrapWord` 仅在合法断点换行，不拆分超长单词；`WrapArbitrary` 允许在任意扩展字素簇边界换行；`WrapNone` 关闭自动换行，仅按显式换行分段。
- **中日韩禁则（`LineBreak`）**：`LineBreakStrict`（默认）遵循 UAX #14 严格禁则，避免行首出现句读与右括号（`。`、`、`、`」`、`）`、`！`、`？`）、日语小假名（`っ`、`ゃ`、`ゅ`、`ょ`）与长音符（`ー`），也避免行尾滞留左括号（`「`、`（`）。`LineBreakNormal` 放宽日语条件行首禁则（小假名与 `ー`），同时保留标点与括号禁则。
- **软连字符、不换行空格与东南亚脚本**：不换行空格（`U+00A0`）与词连接符（`U+2060`）保持词组不断开；软连字符（`U+00AD`）未断行时隐藏，仅在恰好断于其后时渲染为 `-`；无空格的泰语、老挝语、高棉语和缅甸语连续片段按正字法音节边界断行，不会把组合音标、声调或前置元音与基辅音拆开。
- **`Overrun` 与 `MaxLines`**：通过 `MaxLines`（`> 0`）限制最大可见行数，并用 `OverrunClip`、`OverrunEllipsis` 或 `OverrunWordEllipsis` 控制超限截断（默认 `OverrunNone` 不截断）。位图与 SDF 字体包含 `U+2026` 时使用 `…`，否则自动回退为 `...`；平台文本使用 `…`。从右向左（RTL）文本（`DirectionRTL` 或自动检测为 RTL）会在截断后再按双向规则重排，使省略号落在视觉左端。
- **独立辅助函数**：可调用 `LayoutLines` 搭配任意宽度测量函数复用同一套 UAX #14 换行与溢出引擎，用 `LineBreakOpportunities` 直接查询断行字节偏移，或继续使用按字符数计数的 `BreakLines` 与 `Ellipsize`。

## 两端对齐、自适应缩放、制表位、渐变填充与竖排中日韩布局

位图字体（`Options`）、SDF 字体（`SDFOptions`）、平台文本（`PlatformStyle`）与富文本（`RichOptions` 及 `[justify]...[/justify]`）共享五项排版增强（`gameui.Label`、`gameui.Button` 与 `gameui.RichLabel` 同步支持 `MaxHeight`、`FitToBox` 与 `MinScale`）：

- **两端对齐（`AlignJustify`）**：在非末行软换行上将剩余宽度均匀分配到词间空格（无空格中日韩文本分配到字间空隙），同时让段落末行、显式换行与单行文本按双向基方向保持 `AlignStart` 对齐。
- **2D 适配盒框自动缩放（`FitToBox`、`MaxHeight`、`MinScale`）**：在 `[MinScale, Scale]`（或 `Size`/`Font.Size` 的 `[MinScale, 1]` 倍率）内确定性二分搜索最大可用缩放比以适配 `(MaxWidth, MaxHeight)`，在 `MinScale` 处仍溢出时回退至 `Overrun` 截断。
- **制表位（`TabWidth`、`TabStops`）**：将 `'\t'` 展开至显式列停靠点或固定间隔倍数，在测量、自动换行、富文本命中测试与渲染之间完全一致。
- **渐变填充（`TextGradient`）**：在预乘 alpha 安全空间中采样钳制于 `[0, 1]` 的多色标线性渐变，覆盖 BMFont、SDF（正确叠加在描边之上）、平台文本（`core.CanvasLinear`）及富文本（保留显式 `[color=...]` 覆盖）。
- **竖排中日韩布局（`WritingVerticalRL`）**：按自上而下、自右向左排布竖列，依据 `MaxHeight` 配合 UAX #14 禁则自动折列；位图/SDF 字体优先使用竖排表现形式字形，缺失或平台文本路径自动将横排括号与破折号顺时针旋转 90°。
