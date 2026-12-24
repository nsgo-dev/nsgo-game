---
title: sprite
description: 图集、帧、动画和批次，来自打包图片或 Aseprite、TexturePacker 的导出文件。
group: 2D 游戏
order: 37
---

`game/sprite` 负责加载打包好的精灵图集、按固定步长播放帧动画，并按 Z 顺序将精灵批次绘制到 NSGo 的 `core.Canvas` 中。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/sprite"
```

## 从 TexturePacker 和 Aseprite 加载图集

`Atlas` 把一张打包图片（`Image`）、按名称索引的帧（`Frames`）和可选的按名称索引的动画（`Animations`）组合在一起。

`LoadAtlas(img, data)` 读取以下工具导出的 JSON：

- **TexturePacker**：“JSON (Hash)” 和 “JSON (Array)”
- **free-tex-packer** 以及其他写出 Pixi.js 所读 JSON hash 的工具：帧没有 `pivot` 时，用它的 `anchor` 作为轴心
- **Aseprite**：`json-hash` 和 `json-array`（开启 frame tags 导出后会自动填充 `Animations`）

把打包好的 PNG 放到 `resources/` 下供 NSGo 以 `"asset:..."` 加载，用 `//go:embed` 将 JSON 直接嵌入二进制：

```go
//go:embed resources/hero.json
var heroJSON []byte

atlas, err := sprite.LoadAtlas(core.Src("asset:hero.png"), heroJSON)
if err != nil {
	return err
}
```

### 导出设置与缩放

- **旋转**：TexturePacker 旋转过的帧（`"rotated": true`，顺时针转四分之一圈存放）加载后 `Frame.Rotated` 为真，精灵、九宫格、平铺精灵、`Frame.SubRect` 截取的部分和效果绘制时会把它转回来，看起来与正向打包的帧相同。`EffectShader` 拒绝旋转帧和网格帧，这类帧请通过 `Batch` 绘制。粒子发射器、`vn` 立绘和像素级命中检测都支持这两类帧；`render3d.Sprite3D` 会拒绝它们。
- **多边形打包**：TexturePacker Polygon 算法写出的 `vertices`、`verticesUV` 和 `triangles` 加载为 `Frame.Mesh`。帧带网格的精灵只绘制网格的三角形，不会画出多边形打包图集中与它共用矩形的相邻帧碎片。碰撞 `Shapes`、`Points`、轴心和命中检测仍使用未裁剪帧的点坐标。
- **帧名称唯一**：重复的帧名称会返回错误。
- **高倍图（`meta.scale`）**：所有帧矩形、偏移量和原始尺寸都会除以 `meta.scale`（默认为 `1`）。以 `"scale": "2"` 导出的 2x 图集会换算为 1x 点坐标，与 NSGo 的点坐标系一致。

### 手写图集

对于简单的规则精灵表、原型或测试，可以直接手写 `Atlas` 字面量，不需要 JSON：

```go
sheet := &sprite.Atlas{
	Image: core.Src("asset:sheet.png"),
	Frames: map[string]sprite.Frame{
		"hero": {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"coin": {Name: "coin", X: 16, Y: 0, W: 8, H: 10, OffsetX: 4, OffsetY: 3, Width: 16, Height: 16},
	},
}
```

## 裁剪帧（Trimmed frames）

打包工具通常会裁掉每帧四周的透明边缘以节省图集空间。`Frame` 同时记录图集里的裁剪矩形和未裁剪时的原始画框：

`Frame` 还携带可选的烘焙 2D 碰撞多边形（`Shapes`）与命名图像点（`Points`），两者均以未裁剪画框左上角为原点、以点为单位：

```go
type Frame struct {
	Name             string
	X, Y, W, H       float32                // 图集图片中的裁剪矩形，单位为点
	OffsetX, OffsetY float32                // 裁剪矩形在未裁剪画框内的偏移
	Width, Height    float32                // 未裁剪时的帧尺寸（未裁剪时等于 W、H）
	PivotX, PivotY   float32                // 未裁剪帧内的锚点，从左上角起算
	Shapes           [][]math2d.Vec2        // 凸碰撞多边形，在 Y 向下坐标系下按顺时针绕序
	Points           map[string]math2d.Vec2 // 命名图像点（如 muzzle、hand、feet 等）
	FlipX, FlipY     bool                   // 镜像绘制存储的画面（见“镜像帧”）
}
```

`Sprite` 的 `OriginX`、`OriginY`、`FlipX`、`FlipY`、旋转和缩放都以未裁剪画框（`Width`、`Height`）为准。因此裁剪透明边缘绝不会让角色在切换动画帧时脚底、命名点或碰撞多边形漂移错位。

使用 `Frame.SubRect(x, y, w, h)` 可在未裁剪帧坐标系（`[0, Width] × [0, Height]`）中裁剪子矩形。它会将请求矩形裁剪到未裁剪边界内、与已裁剪像素区域求交，并同步调整 `X`、`Y`、`W`、`H`、`OffsetX`、`OffsetY`、`Width` 与 `Height`，同时保留 `Name`、`FlipX` 和 `FlipY`。非有限、非正尺寸或完全越界的子矩形返回空帧。

## 碰撞多边形与命名图像点

在图片的 `.import.yaml` 伴随文件中配置 `image.collision`、`image.points` 和 `image.cellPoints`（见 [assets](assets.md#图片碰撞多边形与命名图像点)），`go tool game assets` 与 `go tool game pack` 会在打包阶段使用 marching squares 追踪透明通道轮廓、将每个凸部简化到最多 `maxVertices`（默认 `8`）个顶点、把凹轮廓拆分为凸多边形，并将 `shapes` 与 `points` 写入图集 JSON。运行时绝不做图像像素追踪。

`LoadAtlas` 会读取以下内容，并拒绝凹的、自相交的、没有面积的或顶点多于 `MaxShapeVertices`（8）个的帧形状，报告帧名与形状序号；`CheckShape` 执行同样的检查，`go tool game check` 也会报告这样的图集：

- 打包图集中的 `frames.<name>.shapes` 与 `frames.<name>.points`，并将所有坐标除以 `meta.scale`。
- Aseprite 导出中带有 `pivot` 的 `meta.slices` 条目，按关键帧区间把 `bounds + pivot` 写入对应帧（以及 `Atlas.Animations`）的 `Frame.Points[slice.name]`。

通过 `Sprite.PointWorld(name)` 与 `Sprite.ShapesWorld()` 可获取已应用 `FlipX`、`FlipY`、`OriginX`/`OriginY`、`ScaleX`/`ScaleY`、`SkewX`/`SkewY`、`Rotation` 和 `(X, Y)` 的世界（绘图）坐标：

```go
if muzzle, ok := hero.PointWorld("muzzle"); ok {
	spawnBullet(muzzle.X, muzzle.Y, hero.FlipX)
}
```

当精灵被镜像翻转（`FlipX`、`FlipY` 或负缩放）时，`ShapesWorld()` 会反转多边形顶点顺序，确保每个多边形在 Y 向下坐标系下保持顺时针绕序。在场景文件中为 `collider2d`（或 `trigger2d`）设置 `shape: sprite`，2D 物理就会直接使用当前帧的 `Shapes`，并在 `PhysicsScene.Step`（或 `PhysicsScene.SyncSpriteColliders`）中自动跟随帧切换、翻转、缩放与旋转。`dynamic` 的 `body2d` 把帧的每个形状作为一个子形状，合成一个 `physics.CompoundShape` 碰撞，因此凹形精灵保留自己的缺口；物理无法使用的形状（包括被精灵缩放压扁的）会让 `BuildPhysics` 失败，并报告帧名与形状序号。

## 镜像帧

只渲染对称角色一侧（东、东北、东南）并让另一侧复用这些像素的烘焙工具，会把镜像帧写成源帧条目的副本，再加上 `"flipX": true`（或 `"flipY": true`）：

```json
"walk_W_0": {"frame": {"x": 0, "y": 0, "w": 10, "h": 20}, "pivot": {"x": 0.25, "y": 1}, "flipX": true}
```

翻转条目的其余字段（`frame`、`spriteSourceSize`、`sourceSize`、`pivot`、`shapes`、`points` 以及切片关键帧）都描述存储的、未镜像的画面，因此两个名字共用同一块矩形。`LoadAtlas` 会设置 `Frame.FlipX` 与 `Frame.FlipY`，精灵绘制这样的帧时会像负缩放那样以原点为轴镜像：画面、轴心、原点、碰撞多边形和命名点都移到另一侧，所以在翻转帧与未翻转帧之间切换的动画能让角色脚底保持不动。`Sprite.FlipX` 与 `Sprite.FlipY` 叠加在帧的翻转之上，因此在翻转帧上再设置它们，会绘制未镜像的存储画面。

## Animation

`Animation` 依次播放一组 `AnimationFrame`，每帧都有自己的 `Duration`，在 `gameloop.Loop.Update` 中通过 `Update(dt)` 推进：

```go
type Animation struct {
	Frames []AnimationFrame
	Loop   bool
	// ...
}

type AnimationFrame struct {
	Frame    Frame
	Duration time.Duration
}
```

`Animation` 是一个保存播放状态（当前帧索引、已播放时长和完成标志）的值类型。从 `atlas.Animations` 复制一份给每个实体，就能各自独立播放：

```go
walk := atlas.Animations["walk"]
attack := atlas.Animations["attack"]
```

`Animation` 的方法：

- `Update(dt)`：向前推进 `dt`，跨过 `dt` 所覆盖的所有帧（乃至多个完整循环）。
- `Frame()`：返回当前显示的 `Frame`（无帧时返回零值 `Frame`）。
- `Index()`：返回当前帧在 `Frames` 中的索引。
- `Done()`：报告不循环的动画是否已经把最后一帧显示满该帧的时长。
- `Reset()`：重置到第 0 帧并清除 `Done()`。

### Aseprite 帧标签

加载 Aseprite 导出文件时，`meta.frameTags` 中的每个标签都会成为 `atlas.Animations` 中的一项：

- 每帧时长取自导出数据中的毫秒数 `duration`（标签覆盖的每一帧都必须有正的时长）。
- 支持的播放方向：`"forward"`（默认）、`"reverse"`、`"pingpong"` 和 `"pingpong_reverse"`。
- 未设置 `repeat`（或 `repeat: 0`）时 `Loop` 为 `true`；设置了 `repeat: N` 时展开为播放 `N` 趟的非循环动画（`Loop: false`）。往返（ping-pong）标签把每一趟计作一次重复，且折返端点的帧不会连续显示两次。

### 手写动画

对于不带帧标签的 TexturePacker 图集，可以从 `atlas.Frames` 手动组装 `Animation`：

```go
spin := sprite.Animation{
	Loop: true,
	Frames: []sprite.AnimationFrame{
		{Frame: atlas.Frames["coin_0.png"], Duration: 100 * time.Millisecond},
		{Frame: atlas.Frames["coin_1.png"], Duration: 100 * time.Millisecond},
		{Frame: atlas.Frames["coin_2.png"], Duration: 100 * time.Millisecond},
	},
}
```

## Sprite 摆放与变换

`Sprite` 把一帧放到 `core.Drawing` 中。它的零值 `ScaleX`、`ScaleY` 和 `Alpha` 都是 0，所以不会绘制任何内容；用 `sprite.NewSprite(frame)` 可以得到原始尺寸（`1, 1`）、完全不透明（`1`）的精灵：

```go
hero := sprite.NewSprite(walk.Frame())
hero.OriginX = hero.Frame.Width / 2
hero.OriginY = hero.Frame.Height // 把原点锚定在角色脚底
hero.X, hero.Y = 120, 200
```

`Sprite` 的字段：

| 字段 | 含义 |
| --- | --- |
| `Frame` | 当前要绘制的 `Frame`；零值帧（`W <= 0` 或 `H <= 0`）不绘制。 |
| `X`、`Y` | 精灵原点在绘图中的坐标，单位为点。 |
| `OriginX`、`OriginY` | 未裁剪帧内的锚点，从左上角起算。 |
| `Rotation` | 绕原点顺时针旋转的弧度。 |
| `ScaleX`、`ScaleY` | 绕原点的缩放比例；负值表示绕原点镜像；`0` 不绘制。 |
| `SkewX`、`SkewY` | 绕原点的弧度倾斜角（`SkewX` 将 `+Y` 轴向 `+X` 倾斜，`SkewY` 将 `+X` 轴向 `+Y` 倾斜，与 `math2d.TRSSkew` 一致）。 |
| `FlipX`、`FlipY` | 在摆放前将画面在未裁剪画框内左右/上下翻转，原点位置保持不变，叠加在帧自身的翻转之上。 |
| `Alpha` | 不透明度，范围 `[0, 1]`；`<= 0` 不绘制。绘制该精灵时会替换当前绘图的透明度；要让一组精灵一起淡出，请设置 `Batch.Alpha`。 |
| `Tint` | 一个 `core.Color`，在合成前与帧的红、绿、蓝和透明度通道相乘；零值和不透明白色按原样绘制，其他透明度为 `0` 的着色不绘制任何内容。要让精灵淡出，请降低 `Alpha`：着色渐变到透明黑色时就等于零值，会按原样绘制帧。 |
| `Effect` | 可选的 `*Effect`，只对当前精灵自身的像素应用纯色闪白/剪影、透明度描边、溶解、调色板替换或自定义像素钩子。着色器可用且 `Custom == nil`、`len(PaletteSwap.Entries) <= MaxShaderPaletteEntries` 时经 `Drawing.SetShader` 在 GPU 上运行，否则自动降级到 CPU 缓冲区。 |
| `Shader` | 可选的 `core.ShaderPaint`，经 `Drawing.SetShader` 对该精灵着色（`image0` 为图集，`image1..image3` 为画笔附带的辅助纹理）。优先级高于 `Effect`、`ColorMatrix` 与 `Batch.Shader`。相邻且共享同一画笔的精灵合并进同一次 `DrawAtlas`。 |
| `ColorMatrix` | 可选的 `*ColorMatrix`，应用 4×5 非预乘 RGBA 颜色变换（在 `Batch.ColorMatrix` 之前生效）。通过 `Drawing.SetShader` 运行（相同矩阵可合并进 `DrawAtlas`），在 `-tags nsgo_noshader` 下自动降级到 CPU 路径。 |
| `Filters` | 可选的 `*FilterStack`，将精灵渲染到可复用的带溢出边距 `core.OffscreenCanvas` 并按序执行可组合 2D 滤镜（`DropShadowFilter`、`GlowFilter`、`BlurFilter`、`ColorMatrixFilter`、`ChainFilter`）。 |
| `Mask` | 可选的 `*Mask`，将精灵裁剪到矩形（`RectMask`）、圆角矩形（`RoundRectMask`）、圆形（`CircleMask`）、椭圆（`EllipseMask`）、多边形（`PolygonMask`）、任意 `*core.Path`（`PathMask`）或柔和透明通道纹理（`AlphaMask`，经 `core.OffscreenCanvas` 与 `CompositeDestinationIn` 合成）。设置 `Inverse: true` 或调用 `InvertMask(m)` 可改为反向镂空挖洞（几何遮罩使用 `EvenOdd` 外框反向裁剪，透明纹理与反向 `NonZero` 路径遮罩使用 `CompositeDestinationOut`）。 |
| `Z` | 批次中的前后顺序；`Z` 越大越靠前绘制。 |

`NewSprite` 把原点设在帧的轴心。场景对象的精灵始终使用当前所显示帧的轴心，因此各帧轴心不同的动画也能保持脚下不动；对象的 `originX` 或 `originY` 会取代轴心，`sprite.ignorePivot: true` 则在两者都为 0 时仍使用它们。

着色只改变精灵自身的像素：它通过 NSGo 的 `DrawTintedImageFrom` 绘制，先把图像各通道与着色相乘，再以默认的 source-over 模式合成，因此透明像素不会改变精灵下方已有的内容。`Tint` 可以与 `Alpha`、`Blend` 和 `Mask` 在同一次绘制中组合使用：

```go
hit := sprite.NewSprite(atlas.Frames["slime.png"])
hit.Tint = core.RGB(0xff6060) // 受伤时闪红
ghost := hit
ghost.Tint = core.RGBA(0x80c0ff, 0.5) // 淡蓝色，不透明度减半
```

在 Web 上，跨域的图集图片必须允许匿名 CORS 请求，NSGo 才能为它的像素着色。在 HarmonyOS 上，NSGo 可以为从字节或应用资源加载的图集着色，但着色尚未在真机上验证，而由像素缓冲区或离屏图像构建的图集目前在那里不会绘制。

## 单个精灵特效

`Sprite.Tint` 是乘法着色（深色像素在白色着色下仍保持深色），而 `game/postfx` 作用于整个游戏视图。要为单个精灵添加受击闪白、剪影、描边、溶解或调色板替换，同时不改变相邻精灵或精灵下方已绘制的内容，请设置 `Sprite.Effect`：

```go
fx := &sprite.Effect{
	Flash:   sprite.Flash{Color: core.RGB(0xffffff), Strength: 0.8}, // 或 sprite.Silhouette(core.RGB(0xffffff))
	Outline: sprite.Outline{Color: core.RGB(0xffdd00), Thickness: 1},
}
hero.Effect = fx

// 参数可以每帧修改；清零后精灵会自动回到 DrawAtlas 合批路径。
fx.Flash.Strength = 0
```

`Effect` 上的各个阶段按固定顺序组合执行：

1. **`PaletteSwap`**：在非预乘 8 位 sRGB 空间中按顺序匹配 `Entries`（允许 `Tolerance` 容差，先匹配者生效），并按 `To` 的不透明度缩放像素 alpha。
2. **`Sprite.Tint`**：若同时设置了 `Tint`，在基础精灵颜色上执行乘法着色（因此闪白和描边不会被基础着色压暗）。
3. **`Dissolve`**：丢弃噪声值低于 `Threshold`（`[0, 1]`）的像素，并可将 `[Threshold, Threshold+EdgeWidth)` 范围内的存活像素向 `EdgeColor` 混合。默认使用由 `Seed` 与单元大小 `Scale` 控制的确定性哈希/值噪声，也可采样自定义灰度 `Noise` 图像。
4. **`Flash`**：按 `Strength`（`[0, 1]`）把非透明像素的 RGB 向 `Flash.Color` 插值并保留每个像素的透明度。`Silhouette(color)` 等价于 `Strength: 1`。将 `assist.ReduceFlashes` 设为 `Effect.ReduceFlashes` 或 `Batch.ReduceFlashes` 后，玩家开启“减弱闪烁”时闪光强度会被限制在 `ReducedFlashStrength`（`0.2`），且高饱和红色（`R/(R+G+B) >= 0.8`）会被去饱和为低对比度染色。
5. **`Outline`**：在不透明度达到 `AlphaThreshold`（默认任意非零透明像素）的区域外围绘制宽度为 `Thickness`（源像素单位）的纯色描边。缓冲区会自动在四边扩展 `ceil(Thickness)` 像素的透明边距，因此紧裁剪帧不会被截断，图集中紧邻的其他帧也不会渗色到描边里。
6. **`Custom`**：可选的逐像素回调 `func(x, y, w, h int, r, g, b, a float32) (nr, ng, nb, na float32)`，在所有内置阶段之后运行于预乘 RGBA 通道上。

### GPU 着色器视图（`EffectShader`）

当单个精灵需要作为独立 GPU 着色器节点渲染时（例如用 `core.AnimatedNode` 在平台帧时钟上零提交驱动 Boss/立绘特效，或在支持 GPU 的平台上直接对 `asset:` URI 图集运行全部特效），可以使用 `EffectProgram`、`Effect.Uniforms` 和 `EffectShader` 通过 Kage 片段着色器（`core.Shader`）运行相同的内置阶段（GPU 调色板替换支持最多 `MaxShaderPaletteEntries` = 8 项）：

```go
sh, err := sprite.EffectShader(atlas, hero)
if err != nil {
	return err
}
sh.Uniforms["FlashStrength"] = flashNode // 跟随平台帧时钟动画，无需每帧提交
```

`EffectProgram` 仅在首次调用时延迟编译，因此只使用 `Batch.Draw` 的游戏不会链接 NSGo 的着色器编译器。

### 单精灵开销

- **未激活 `Effect`**：`nil` 或全零/未激活的 `*Effect` 只增加一次空指针/布尔检查，继续走 `Batch` 的 `DrawAtlas` 合批路径，无额外绘制调用或像素开销。
- **`Batch.Draw` 中的静态特效**：每个带特效的精灵占用 `Batch` 中一个复用的槽位缓冲区。当图集版本、帧矩形、着色与特效参数与上一帧相同时，`Batch.Draw` 跳过像素重算并复用相同的 `ImageSource.Version`，NSGo 不会重新拷贝或上传纹理（32×32 精灵约 `0.21 µs`）。
- **`Batch.Draw` 中每帧变化的参数**：`Batch` 原地复用每个槽位的 `*image.RGBA` 和 alpha 临时切片（仅在尺寸超出容量时扩容，并在空闲时收缩多余尾槽），每帧修改 `Flash.Strength`、`Outline.Thickness`、`Dissolve.Threshold` 或 `PaletteSwap.Entries` 均不会产生新的像素缓冲区分配，并单调递增 `ImageSource.Version`。开销与帧像素面积线性相关（`W × H`，开启 `Outline` 时对非完全不透明边缘像素额外检查约 `πr²` 邻域）。Apple Silicon（`-cpu 1`）上 `BenchmarkSpriteEffects` 参考读数：

| 特效（32×32 精灵，每帧修改参数） | 单精灵 CPU 耗时 | 每帧堆分配 |
| --- | ---: | ---: |
| `Flash`（16×16） | 0.84 µs | 1（`96 B`，`DrawOp` 图像值） |
| `Flash`（32×32） | 3.3 µs | 1（`96 B`） |
| `Outline`（1 px，32×32） | 6.2 µs | 1（`96 B`） |
| `Outline`（2 px，32×32） | 13.1 µs | 1（`96 B`） |
| `Dissolve` + 边缘发光（32×32） | 7.1 µs | 1（`96 B`） |
| 静态 `PaletteSwap`（32×32，命中缓存） | 0.21 µs | 1（`96 B`） |

- **GPU `EffectShader`**：每个精灵视图占用一个 `core.Shader` 表面（图集纹理上传到 GPU 后无需每帧 CPU 像素写入或上传；适合少量主角/Boss/UI 精灵，不适合数百个合批实体）。

### 各目标平台行为与降级方案

当 GPU 着色器可用时，`Batch.Draw` 通过 `EffectProgram()` 与 `Drawing.SetShader` 直接在 GPU 上运行 `Sprite.Effect`（`Flash`、`Outline`、`Dissolve`、最多 `MaxShaderPaletteEntries` = 8 项的 `PaletteSwap`，并可与 `ColorMatrix` 组合）——对像素缓冲区、编码 `Data` 以及仅 URI（`core.Src("asset:...")`）图集全部生效，且每帧零 CPU 像素缓冲区上传。

在 `-tags nsgo_noshader`、设置了 `Effect.Custom != nil`、`len(PaletteSwap.Entries) > MaxShaderPaletteEntries`，或在可读像素的图集上 `Outline.Thickness > 4`（以对细精灵保持精确欧氏距离描边）时，`Batch.Draw` 会自动降级到复用的 CPU `effectSlot` 像素缓冲区（只要图集提供 `Pixels` 或 `Data`）。无 GPU 着色器的仅 URI 图集上，完全溶解会跳过绘制，`Flash` 降级为 `DrawTintedImageFrom`，其余阶段按原样绘制。

### 自定义 GPU 着色器与颜色矩阵

可将自定义 `core.ShaderPaint`（支持 `image1..image3` 辅助纹理及 `core.AnimatedNode` 动画 uniform）挂到 `Sprite.Shader` 或 `Batch.Shader`，或将 4×5 非预乘 `*sprite.ColorMatrix`（`IdentityColorMatrix`、`Grayscale`、`Brightness`、`Invert`、`HueRotate`、`Mul`、`Paint`、`ColorMatrixProgram`）挂到 `Sprite.ColorMatrix` 或 `Batch.ColorMatrix`：

```go
gray := sprite.Grayscale()
batch.ColorMatrix = &gray // 所有可合批精灵合并进同一次带着色器的 DrawAtlas
hero.Shader = customProg.Paint(core.Uniforms{"Time": clock}, noiseTex)
```

- **优先级**：`Sprite.Shader` > `Sprite.Effect`（可与 `ColorMatrix` 组合）> `Sprite.ColorMatrix`（先于 `Batch.ColorMatrix` 生效）> `Batch.Shader` > `Batch.ColorMatrix`。
- **合批与隔离**：相邻且满足 `DrawAtlas` 条件、共享相同有效 `ShaderPaint`（包括 `Batch.Shader` 或相同 `ColorMatrix`）的精灵保持在同一次 `DrawAtlas` 调用中；每次着色均通过 `Save`/`ClearShader`/`Restore` 清理并恢复状态，绝不泄漏到后续精灵或调用方。
- **预乘透明度与降级**：`ColorMatrix` 先解预乘再执行 4×5 矩阵并重新预乘，保证透明像素保持透明，且在 GPU 与 CPU 路径下均在 `Sprite.Tint` 之后生效；在 `-tags nsgo_noshader` 下自动降级到 CPU 像素路径。

### 可组合 2D 滤镜栈（`FilterStack`）

将 `*sprite.FilterStack`（`NewFilterStack(...)`）挂到 `Sprite.Filters`、`Batch.Filters` 或 `scene.Layer.Filters`，即可先把目标绘制到可复用的 `core.OffscreenCanvas`（按各激活滤镜的溢出范围自动扩展透明边距，防止阴影、外发光或模糊在边缘被截断），再按序执行内置滤镜：

- **`DropShadowFilter`**：偏移（`OffsetX`、`OffsetY`）、高斯 `Blur`、`Color` 与 `Alpha`，按偏移加模糊自动做非对称扩边。
- **`GlowFilter`**：柔和外发光（`Inner: false`，四周扩边 `ceil(Radius)`）或内边缘发光（`Inner: true`，零外部扩边），支持 `Radius`、`Color` 与 `Intensity`。
- **`BlurFilter`**：基于可复用离屏画布的多遍可分离 1D 高斯模糊（`Radius`、`Passes`），四周扩边 `ceil(Radius * Passes)`。
- **`ColorMatrixFilter`**：4×5 `ColorMatrix` 滤镜（零扩边）。
- **`ChainFilter`**：通过 `NewChainFilter(chain, uniforms, textures)` 包装任意 `FilterChain`（如 `*postfx.Chain`）或通过 `NewPipelineFilter` 包装多遍 `FilterPipeline`（如 `*postfx.Pipeline`），按 `MaxSampleOffset` 与可选 `ExtraPadding` 自动扩边。

离屏槽位 ID 在跨帧与尺寸变化时原地复用（仅递增 `Version`）；不同目标通常应各自持有独立的 `FilterStack` / `BlurFilter` 实例（嵌套复用会按深度隔离槽位，避免产生循环 ID）。不再使用时调用 `Dispose()` 释放；已释放的 `FilterPipeline` 会安全跳过，不会静默丢弃绘制内容。在 `-tags nsgo_noshader` 下安全降级且不发出着色器指令。

## Batch 与 Z 排序

`Batch` 把来自同一个 `Atlas` 的一组精灵绘制到 `*core.Drawing` 中：

```go
batch := &sprite.Batch{
	Atlas:   atlas,
	Sprites: []*sprite.Sprite{&shadow, &hero, &weapon},
}

// 在 core.Canvas.Draw 中：
batch.Draw(d)
```

- **排序**：`Draw` 在内部临时切片上按 `Z` 从小到大做稳定排序（`Z` 最小的先画，`Z` 相同的保持 `Sprites` 中的顺序）。`batch.Sprites` 本身的顺序不会被修改。
- **绘图状态**：`Draw` 会把 `d` 的变换矩阵、透明度、混合方式和裁剪区域原样恢复成绘制前的样子。
- **绘制调用**：按 Z 顺序相邻、只做了平移、旋转和等比缩放（`ScaleX == ScaleY`，或同时设置两个翻转）、无倾斜、使用默认 `Blend` 且没有自己的 `Mask` 的精灵，合并为一次 NSGo `DrawAtlas`。带倾斜、镜像、非等比缩放、设置了混合方式或遮罩的精灵，以及只有一个精灵的连续段，各自调用一次 `DrawImageFrom`；倾斜、旋转、镜像、半透明、混合或遮罩时包在 `Save`/`Restore` 中。
- **网格帧**：按 Z 顺序相邻、帧带 `Mesh`、使用默认 `Blend` 且没有自己的 `Mask` 和生效 `Effect` 的精灵，不论平移、旋转、缩放、镜像还是着色，都合并为一次 NSGo `DrawVertices`；透明度对连续段的切分与 `DrawAtlas` 相同。
- **连续段中的透明度**：完全不透明的连续段沿用当前绘图的透明度，与单个精灵相同。半透明的连续段在 `Save` 与 `Restore` 之间先把透明度设为 `1`，再使用每个精灵自己的 `Alpha`，因此 `Alpha` 仍然替换绘图的透明度。从不透明精灵切换到半透明精灵时开始新的连续段。
- **整批淡出**：在 `Draw` 外调用 `Drawing.SetAlpha` 只会让完全不透明的精灵变淡，因为半透明精灵的 `Alpha` 会替换它。请改为设置 `Batch.Alpha`：`Draw` 会把它乘进每个精灵的 `Alpha`，与 `game/scene` 层的 `Opacity` 相同，且不修改 `Sprites`。`0` 与 `1` 及以上的值保留各精灵自己的 `Alpha`；负数或非有限值（NaN、无穷大）的 `Batch.Alpha` 不绘制任何内容。
- **按深度排序的场景层**：`game/scene` 中按 Y（`SortY`）或自定义键排序的层逐个绘制精灵，每个精灵都是只有一个精灵的连续段，仍然各自调用 `DrawImageFrom`。只有不按精灵排序的层和直接绘制的批次才使用 `DrawAtlas`。
- **跳过的精灵**：位置、原点、旋转、缩放或透明度为 NaN 或无穷大的精灵不绘制任何内容，没有 `Atlas` 的批次同样不绘制。

绘制结果与每个精灵一次 `DrawImageFrom` 相同：测试回放两种记录并逐一比较绘制出的每个矩形，模糊测试对随机批次做同样的比较，`gametest.RenderOps` 渲染两者得到完全相同的像素。

## 运行时动态图集（`DynamicAtlas`）

离线打包工具（`go tool game pack` 与 `go tool game assets`）无法预先打包在运行时才到达的图片：挂载的 DLC 资源包美术、逐个加载的背包/商店图标与立绘、`pkg/pixelfx` 生成的帧，或从线上服务下载的玩家头像。`DynamicAtlas` 在运行时把尺寸不超过上限的零散图片打包到共享的 `core.OffscreenImage` 图集页中，使来自不同图片的精灵能够合并进 `Drawing.DrawAtlas`：

```go
pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
	PageSize:    1024,
	MaxFrame:    256,
	Padding:     1,
	Extrude:     1,
	Memory:      mem, // 可选的 *gamedebug.MemoryTracker（直接实现 sprite.MemoryReporter）
	MemoryGroup: "icons",
})

frame, ok := pages.AddImage("potion", potionImg) // 已解码的 image.Image
// 或 pages.Add("avatar", avatarSrc)             // 带 Pixels、Data、Offscreen 或已设 Size 的 URI 的 core.ImageSource
if ok {
	icon := sprite.NewSprite(frame)
	batch := &sprite.Batch{Atlas: pages.Atlas(0), Sprites: []*sprite.Sprite{&icon}}
	_ = batch
}

pages.Remove("potion") // 释放矩形空间供复用，且仅使所在页失效
```

- **打包与复用**：每页在固定正方形尺寸（`PageSize`，默认 `1024`）上使用确定性的最佳高度匹配货架打包器（Best-Height-Fit shelf packer）。`Remove(name)` 会归还该帧占用的矩形区域、水平合并相邻空闲区间、纵向合并相邻空货架，并在整页清空时彻底重置该页。对于相同的 `Add` / `AddImage` / `Remove` 调用序列，放置结果完全确定，保证黄金图测试稳定。
- **单页失效**：每一页都由独立的 `core.OffscreenImage` 承载。新增、替换或删除帧只会使发生变更的那一页失效（在下一次绘制前的多次修改会合并为一次重录），不会影响其他页。`Batch.Draw` 会自动从该页的 `OffscreenImage.Source()` 刷新 `Atlas.Image`，因此图集变更后无需重新获取 `Atlas(i)`。
- **普通 `*sprite.Atlas` 页面**：`Atlas(i)` 返回普通的 `*Atlas`（越界时返回 `nil`），`Batch`、`Animation` 与 `scene` 对象均可原样使用。`Frame(name)` 与 `PageOf(name)` 支持跨页按名称查找，`PageCount()`、`Len()` 与 `MemoryBytes()` 用于查询当前用量。
- **尺寸限制与拒绝策略**：超过 `MaxFrame`（默认 `min(256, PageSize)`）的图片、加上外扩边距后超过 `PageSize` 的帧、尺寸未知的来源（如未设置 `Size` 的纯 URI `core.ImageSource`）或超出 `MaxPages` 上限的添加都会被拒绝（返回 `ok == false`），调用方可按原方式单独绘制。替换已有名称时，尺寸相同会原地更新；校验失败则保留原有帧不变。
- **间距与外扩**：`Padding` 在相邻块之间保留透明间隔像素；`Extrude` 将每帧边缘与四角像素向外复制以防止采样渗色，同时返回的 `Frame` 矩形仍精确指向内侧原图区域。`AddImage` 与 1:1 `Pixels` 来源会拷贝快照为预乘 RGBA，调用方后续修改原缓冲区不会影响已打包的页面。
- **内存统计与生命周期**：将 `*gamedebug.MemoryTracker`（或任意 `sprite.MemoryReporter`）传入 `DynamicAtlasOptions.Memory`，即可把每个已分配页面按 `gamedebug.AssetAtlas` 记入追踪器（`MemoryGroup` 默认为 `"dynamic_atlas"`）。`Clear()` 清空所有帧并重置各页打包状态但保留已分配页面供复用；`Release()`（也会自动注册到 `cx.Cleanup`）释放全部 `OffscreenImage` 并从内存追踪器中注销所有页面。

### 使用 `DrawAtlas` 前后的记录开销

`BenchmarkBatchRecord` 记录一帧 1,000 个和 5,000 个移动中的精灵（其中五分之一带旋转和缩放），分别用每个精灵一次 `DrawImageFrom`（`per-sprite`）和 `DrawAtlas`（`atlas`）。它只计算 CPU 上的记录时间，不包括平台的绘制。`sprites/60Hz` 是 16.7 ms 除以每个精灵的记录时间，是任何一帧都达不到的上限，而不是实测的每秒 60 帧下的精灵数：

```sh
go tool nsgo test ./pkg/sprite -- -run '^$' -bench BatchRecord -benchmem -cpu 1 -benchtime 2s
```

2026-11-23 在一台共用的 24 核 x86-64 Linux 机器上的读数；耗时随机器负载变化，分配次数不变：

| 精灵数 | 每帧记录耗时 | 每帧分配次数 | 16.7 ms 内可记录的精灵数 |
| ---: | ---: | ---: | ---: |
| 1,000 | 219 µs → 81 µs | 1,000 → 3 | 76,000 → 206,400 |
| 5,000 | 926 µs → 586 µs | 5,000 → 3 | 90,000 → 142,300 |

记录只是一帧中较小的部分，平台仍要逐个绘制精灵。本仓库的 `Batch` 在设备上保持每秒 60 帧时最多能画多少个精灵，改动前后都还没有测量（[#28](https://github.com/nsgo-dev/nsgo-game/issues/28)）。

NSGo 自己的[大量精灵对比](https://github.com/nsgo-dev/nsgo/blob/main/docs/architecture/performance.md#canvas-atlas-batching)把 `DrawAtlas` 与每个精灵一次 `DrawImageFrom` 相比，用的是它自己的 32 × 32 裁剪图样例而不是这里的 `Batch`，测的是固定精灵数下的帧率：5,000 个精灵在 Pixel 3 XL 上从每秒 29.3 帧升到 39.9 帧，在无头 Chromium 中从 55.5 帧升到 60.0 帧，在 macOS 上从 6.6 帧升到 7.8 帧；1,000 个精灵在 Android 和 Chromium 上本来就能达到每秒 60 帧。Linux 上还没有可靠的读数：在共用的 Ubuntu 虚拟机中，5,000 个精灵单独回放 Cairo 从 20.86 ms 降到 15.81 ms，但端到端帧率随宿主机负载变化，第一次 atlas 运行反而更低（1,000 个精灵从 25.54 降到 10.83，5,000 个从 10.37 降到 1.98），NSGo 认为需要在专用机器上成对测量。

## 可变形 2D 网格、纹理折线与多边形

`sprite.Mesh2D`、`sprite.MeshPlane`、`sprite.MeshRope`、`sprite.Line` 与 `sprite.Polygon` 均将 2D 三角形网格合并为单次 NSGo `Drawing.DrawVertices` 调用完成绘制。`Line` 与 `Polygon` 会缓存三角化后的 `[]core.CanvasVertex` 切片，仅在顶点或样式变化时惰性重建；`Mesh2D`、`MeshPlane` 与 `MeshRope` 复用内部临时缓冲区，在原地修改顶点或脊线坐标时稳态每帧零堆分配。

### 可变形 2D 网格（`Mesh2D`、`MeshPlane`、`MeshRope`）

- **`Mesh2D`**：带索引的 2D 三角形网格（`Vertices []math2d.Vec2`、归一化 `[0, 1]` `UVs []math2d.Vec2`、可选逐顶点 `Colors []core.Color`、`Indices []uint16`、`Texture core.ImageSource`、`X`/`Y`/`OriginX`/`OriginY`/`Rotation`/`ScaleX`/`ScaleY`、`Alpha`、`Tint`、`Blend`、`Mask`、`Z`，以及 `Bounds()` 和 `Contains(p)`）。使用 `NewMesh2D(vertices, uvs, indices)` 获取单位缩放与满不透明度的初始网格。
- **`MeshPlane`**：`NewMeshPlane(width, height, cols, rows)` 创建细分纹理网格（`(cols+1)*(rows+1)` 个顶点、`cols*rows*2` 个三角形、均匀 `[0, 1]` UV），内嵌 `Mesh2D`，适用于旗帜飘动、水面波纹和果冻挤压形变。可通过 `VertexAt(col, row)` 或 `Vertices` 原地修改顶点，并调用 `ResetVertices()` 恢复初始网格。
- **`MeshRope`**：`NewMeshRope(points, width)` 根据可变脊线生成带平滑限幅法线的纹理丝带（安全处理重合点与 180 度折返），支持逐点 `Widths` 与 `Colors`、`LineTextureStretch` 拉伸或按弧长 `LineTextureTile` 平铺 UV，以及 `TextureOffset` 连续 UV 滚动。

```go
flag := sprite.NewMeshPlane(96, 48, 8, 4)
flag.Texture = bannerTex
for c := 0; c <= flag.Cols; c++ {
	for r := 0; r <= flag.Rows; r++ {
		v := flag.VertexAt(c, r)
		v.Y += float32(math.Sin(phase+float64(c)*0.6)) * 3
	}
}
flag.Draw(d)
```

使用 `gametest.RenderOps` 渲染的效果图：[纹理绳索](../../screenshots/sprite-meshes/textured-rope.png)、[纹理地形填充](../../screenshots/sprite-meshes/textured-terrain.png)。macOS 实机截图展示了改动前后的同一场景：[绳索改动前](../../screenshots/sprite-meshes/rope-before.png)、[绳索改动后](../../screenshots/sprite-meshes/rope-after.png)、[地形改动前](../../screenshots/sprite-meshes/terrain-before.png)、[地形改动后](../../screenshots/sprite-meshes/terrain-after.png)。

### 纹理折线（`Line`）

`Line` 将一组 `math2d.Vec2` 顶点展开为带厚度的条带网格，支持沿弧长缩放宽度的宽度曲线（`WidthCurve []CurveStop`）、颜色渐变（`Gradient []ColorStop`）、纹理映射模式（`LineTextureNone`、`LineTextureTile`、`LineTextureStretch`）及连续 `TextureOffset` 滚动、虚线描边（`Dash []float32`、`DashOffset float32`）、1 点外缘抗锯齿羽化（`Antialiased bool`）、折角连接方式（带 `MiterLimit` 斜切回退的 `LineJointSharp`、`LineJointBevel`、`LineJointRound`）、开放端帽（`LineCapNone`、`LineCapBox`、`LineCapRound`）、闭合回路（`Closed: true`）、混合模式（`Blend`）、遮罩（`Mask`）以及 `Contains(p)` 命中测试。

```go
rope := &sprite.Line{
	Points:      []math2d.Vec2{{X: 20, Y: 80}, {X: 120, Y: 130}, {X: 220, Y: 80}},
	Width:       16,
	Texture:     ropeTex,
	TextureMode: sprite.LineTextureTile,
	Joint:       sprite.LineJointRound,
	BeginCap:    sprite.LineCapRound,
	EndCap:      sprite.LineCapRound,
}
rope.Draw(d)
```

- **跨平台无缝平铺与滚动**：`LineTextureTile` 会在每个纹理平铺边界处自动细分线段（使所有顶点的 `TexCoord` 严格落在 `[0, texW] × [0, texH]` 内），并同时在 `WidthCurve` 与 `Gradient` 的控制点处细分，确保即使只有两个端点的直线也能在所有平台上平滑呈现多段宽度曲线与渐变色。`TextureOffset` 按局部弧长点偏移平铺或拉伸模式的 U 坐标。
- **虚线与抗锯齿羽化边**：`Dash` 与 `DashOffset` 按累计弧长切分开放或闭合折线（在精确切点处插值 `WidthCurve`、`Gradient` 与 UV，并为每段虚线生成端帽，对极小虚线步长设有安全上限回退）。`Antialiased: true` 在同一次 `DrawVertices` 调用中沿边缘、折角与端帽外侧附加 1 点 alpha=0 羽化带，且不会放大 `Bounds()` 或 `Contains(p)` 的判定范围。
- **无纹理折线**：当 `TextureMode == LineTextureNone` 或 `Texture` 为空时，`Line` 通过内部共享的 1×1 纯白纹理调用 `DrawVertices`，让 `Color` 与 `Gradient` 正常插值渲染。

### 纹理多边形（`Polygon`）

`Polygon` 使用有界耳切法（ear clipping）对任意凸多边形、凹多边形、自接触轮廓以及多洞轮廓（`Holes [][]math2d.Vec2`）进行三角剖分，支持纯色填充（`Color`）、逐顶点颜色（`VertexColors`）、纹理映射（`Texture`），以及可选的混合模式（`Blend`）、遮罩（`Mask`）和 `Contains(p)` 命中测试：

```go
terrain := &sprite.Polygon{
	Points: []math2d.Vec2{
		{X: 0, Y: 48}, {X: 64, Y: 24}, {X: 128, Y: 44},
		{X: 128, Y: 120}, {X: 0, Y: 120},
	},
	Texture:      stoneTex,
	TextureScale: 1,
}
terrain.Draw(d)
```

- **多镂空洞**：通过 `Holes` 指定一个或多个内部孔洞轮廓，可在纯色、逐顶点着色或平铺纹理多边形中精准挖空而不覆盖洞内区域；退化或位于外部的洞会被安全跳过。
- **UV 映射与平铺**：传入 `UV`（以图像点为单位）可显式指定逐顶点纹理坐标；留空时根据顶点坐标配合 `TextureOffset`、`TextureRotation`（顺时针弧度）与 `TextureScale`（`2` 表示纹理放大为 2 倍，`0` 默认为 `1`）自动派生。跨越纹理边界的三角形会在 `float64` 精度下按规整端点顺序逐格裁剪到各纹理瓦片单元，保证重复地形纹理在所有 NSGo 后端上无缝且无针孔地平铺。
- **反转填充**：开启 `Invert: true`（可选 `InvertBorder`，默认 `100`）可填充多边形外部至扩展包围盒的区域，将原多边形内部留空为洞口。

### 场景组件（`line2d` 与 `polygon2d`）

在 `*.scene.yaml` 场景文件中，可为任意对象挂载内置的 `line2d` 与 `polygon2d` 组件（`version: 1`）。两者都使用 `points`（`FieldPointList`，紧凑的 `[[x, y], ...]` 流式 YAML）保存局部顶点，因此在 2D 编辑器中自动支持可拖动顶点手柄、边中点插点手柄、右键删点以及撤销/重做，并均支持可选的 `blend` 混合模式（同时兼容 `ObjectDoc.Material.Blend`）。`polygon2d` 还支持 `holes`（`FieldPointRings`，每个孔洞一个 `[[x, y], ...]` 环），`line2d` 还支持 `dash`（`FieldFloatList`）、`dashOffset`、`textureOffset` 与 `antialiased`。

```yaml
- id: rope
  x: 40
  y: 80
  components:
    line2d:
      version: 1
      points: [[0, 0], [80, 24], [160, 0]]
      width: 14
      texture: textures/rope.png
      textureMode: tile
      joint: round
      beginCap: round
      endCap: round
```

`sceneformat.Build` 会通过 `ImageResolver`（或回退为 URI）解析 `texture`，构建 `BuiltObject.Line` 与 `BuiltObject.Polygon`，在 `BuiltScene.Draw` 中按精确 Z 顺序并结合对象合成后的 `World` 变换、`WorldAlpha`、`WorldModulate` 以及所在图层的不透明度与色调绘制（经由 `Line.Tint` 与 `Polygon.Tint` 着色，无需重建网格），同时 `sceneformat.Dependencies` 会将其纹理路径作为 `image` 依赖上报。显式写出的 `#00000000` 颜色或渐变色标保持透明；列表超过网格可绘制的上限（`sprite.MaxMeshPoints` 个条目、`sprite.MaxLineStops` 个色标）时，组件校验与 `Build` 会返回指明该字段的 `*ComponentError`。

## 平铺精灵与九宫格面板

### 有界平铺精灵（`TilingSprite`）

`sprite.TilingSprite` 在有界局部矩形 `[0, Width] × [0, Height]` 内重复平铺独立图片 `core.ImageSource`（当 `Frame.W == 0 && Frame.H == 0`）或打包/裁剪图集帧 `Frame`，支持独立的平铺偏移（`TileOffsetX`、`TileOffsetY`）、平铺缩放（`TileScaleX`、`TileScaleY`）、平铺旋转（`TileRotation`）、外层变换（`X`、`Y`、`OriginX`、`OriginY`、`Rotation`、`ScaleX`、`ScaleY`）以及 `Alpha`、`Tint`、`Blend` 和 `Mask`。

```go
water := sprite.NewTilingSprite(atlas.Image, atlas.Frames["water"], 160, 32)
water.TileOffsetX = 12
water.TileScaleX = 1.5
water.Draw(d)
```

轴对齐平铺会在几何层面裁剪每个目标瓦片及其源子矩形，旋转或翻转平铺则严格裁剪到 `[0, Width] × [0, Height]` 并仅采样精确帧区域，确保图集中相邻帧绝不会渗色到平铺区域。超大偏移按瓦片周期取模回绕，非有限或非正尺寸/缩放跳过绘制，极端瓦片数量也有安全上限保护。

### 九宫格面板（`NineSlice`）

`sprite.NineSlice` 保持四个边角不缩放（当目标尺寸小于 `Left+Right` 或 `Top+Bottom` 时按比例缩小边距），并通过 `HorizontalStretch` 与 `VerticalStretch` 独立控制水平边、垂直边和中心区域的填充模式：

- `StretchModeStretch`（默认）：单次拉伸填满目标跨度。
- `StretchModeTile`：按原始尺寸重复平铺，末尾瓦片按剩余空间裁剪。
- `StretchModeTileFit`：重复 `max(1, round(dest / src))` 个完整瓦片并均匀拉伸，避免瓦片被中途截断。

`TileCenter: true` 保持向后兼容（当对应轴为 `StretchModeStretch` 时仅平铺中心格）。设置 `HideCenter: true` 可跳过中心格只绘制四边边框，并支持与 `Sprite` 一致的 `Alpha`（需要显式隐藏时可调用 `SetAlpha(0)`）、`Tint` 与 `Blend`。

### 场景组件（`tiling_sprite` 与 `nineslice`）

在 `*.scene.yaml` 场景文件中，可为任意 2D 对象挂载内置的 `tiling_sprite` 或 `nineslice` 组件（`version: 1`），纹理来源可以是独立 `image` 或图集 `atlas` + `frame`。`nineslice` 的边距既可内联填写（`left`、`top`、`right`、`bottom`），也可通过 `slice` 直接引用 `Atlas.Slices` 中的命名切片：

```yaml
- id: water
  x: 16
  y: 120
  z: 1
  components:
    tiling_sprite:
      version: 1
      atlas: world
      frame: water
      width: 240
      height: 32
      tileScaleX: 1.5
- id: panel
  x: 24
  y: 24
  z: 2
  components:
    nineslice:
      version: 1
      atlas: ui
      frame: frame
      slice: panel
      width: 160
      height: 80
      horizontalStretch: tile_fit
      verticalStretch: tile
```

通过 `sceneformat.RegisterSpriteComponents(reg)`（或 `sceneformat.SpriteComponentRegistry()`）可注册这两种组件。`sceneformat.Build` 会构建 `BuiltObject.TilingSprite` 与 `BuiltObject.NineSlice`（含 `NineSliceWidth`/`NineSliceHeight`），在 `BuiltLayer` 中按精确 Z 顺序交错渲染，在 `BuiltObject.Sync` 时同步变换与调制状态，并在 `sceneformat.Dependencies` 中上报 `image` 和 `atlas` 依赖。

## 保留式 2D 矢量图形（`Graphics` 与 `GraphicsContext`）

`sprite.GraphicsContext` 保留一份与分辨率无关的 2D 矢量路径、填充和描边指令列表，可在多个带独立变换的 `sprite.Graphics` 实例之间直接共享而无需拷贝几何数据。

```go
badge := sprite.NewGraphicsContext()
badge.RoundRect(-30, -20, 60, 40, 10).
	Hole().
	Circle(0, 0, 8).
	FillStyle(sprite.GraphicsFill{
		Gradient: core.CanvasLinear(-30, -20, 30, 20,
			core.GradientStop{Offset: 0, Color: core.RGB(0x4488ff)},
			core.GradientStop{Offset: 1, Color: core.RGB(0x113388)},
		),
	}).
	StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xffffff),
		Width: 2,
		Cap:   core.CapRound,
		Join:  core.JoinRound,
		Dash:  []float32{6, 3},
	})

left := sprite.NewGraphicsWithContext(badge)
left.X, left.Y = 60, 80
right := sprite.NewGraphicsWithContext(badge)
right.X, right.Y = 160, 80
right.Rotation = 0.25
left.Draw(d)
right.Draw(d)
```

- **链式图元、曲线与镂空洞**：支持 `Rect`、`RoundRect`、`RoundRectCorners`、`Circle`、`Ellipse`、`RegularPoly`、`Star`、`Polygon`、`MoveTo`、`LineTo`、`QuadTo`、`CubicTo`、`Arc`、`ArcTo`、`Close`、`Hole`（在 `Fill` 前将后续子路径标记为反向绕序镂空洞）以及 `Cut`（将当前待提交路径从上一条 `Fill` 中挖空）。
- **SVG `d` 路径语法**：`SVGPath(d)` 与 `ValidateSVGPath(d)` 完整解析 SVG 1.1 / SVG 2 路径数据（`M/m`、`L/l`、`H/h`、`V/v`、`C/c`、`S/s`、`Q/q`、`T/t`、`A/a`、`Z/z`），涵盖隐式重复命令、紧凑数值与紧凑圆弧标志、平滑控制点反射及端点到圆心的椭圆弧转换；解析具备原子性，遇到语法错误时直接报错而不修改上下文。
- **填充、描边、包围盒与命中测试**：支持 `Fill`、`FillWithRule`、`FillStyle`（纯色或线性/径向 `core.CanvasGradient`，`core.NonZero` / `core.EvenOdd`）、`Stroke` 与 `StrokeStyle`（线宽、纯色/渐变、`core.LineCap`、`core.LineJoin`、`MiterLimit`、`Dash`、`DashOffset`）。`Bounds()` 返回包含曲线与描边扩展的变换后轴对齐包围盒，`Contains(p)` 精确判定填充、洞口、描边、虚线、线帽、连接点、变换与 `Mask`。
- **场景声明（`graphics2d`）**：在 `*.scene.yaml` 中可为任意对象配置 `graphics2d`（`ObjectDoc.Graphics2D`，并支持 `ObjectOverride.Graphics2D` 覆盖），声明 `shapes`（`rect`、`round_rect`、`circle`、`ellipse`、`regular_poly`、`star`、`polygon`、`svg_path`）、`subpaths`、`holes`、`fill`、`stroke`、`alpha`、`tint` 与 `blend`。`sceneformat.Build` 构建 `BuiltObject.Graphics`，在 `BuiltScene.Draw` 与 `RenderBuilt` 中按精确 `BuiltLayer` Z 顺序绘制，并在 `BuiltScene.HitTest` / `HitTestAll` 中通过 `Graphics.Contains` 精确拾取。

## 使用 nsgotest 测试

因为 `Batch.Draw` 记录的是 `core.Canvas` 上普通的 `core.DrawOp` 指令，你可以用 `nsgotest` 无头检查批次实际绘制了什么：

```go
app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
	return core.Canvas{
		TestID: "stage",
		Style:  core.Style{Width: core.Pt(320), Height: core.Pt(240)},
		Draw: func(d *core.Drawing, _ core.Size) {
			batch.Draw(d)
		},
	}
})
ops := app.Find("stage").Ops
if len(ops) == 0 {
	t.Fatal("expected sprite draw operations")
}
```

批次既会记录 `DrawImageFrom`，也会把精灵记录在 `DrawAtlas` 中，所以应当用 `gametest.ImageDraws(ops)` 检查绘制了什么，而不是统计 `DrawImage` 指令的数量。它返回每个绘制出的图片矩形，包括源矩形、在画布上的四个角、透明度、混合方式、着色、采样方式和裁剪，与记录方式无关。`gametest.AssertSameImages(t, got, want)` 用同样的方式比较两份记录，只比较图片（填充、描边和文字需要另外检查），例如把批次与手写的 `DrawImageFrom` 调用相比；`gametest.RenderOps` 也能渲染 `DrawAtlas`。

### 可选绘制计数器

`Batch.Stats` 可以接收开发诊断用的 `*sprite.DrawCounter`（在 `gamedebug` 中同时提供别名 `gamedebug.DrawCounter`）。同一个计数器也可以挂载到 `tilemap.Tilemap.Stats`、`particles.Emitter.Stats`、`scene.Scene.Stats` 以及 [`gamedebug.Options.DrawCounter`](gamedebug.md#绘制统计)，无需游戏代码手工统计即可在调试浮层和 MCP `game_perf_readout` 中实时查看绘制调用数与合批中断原因。

它会记录 `DrawAtlas` 提交（`AtlasCalls`、`AtlasSprites`）、网格帧精灵的 `DrawVertices` 连续段（`MeshCalls`、`MeshSprites`）、单精灵/单瓦片绘制（`SingleCalls`）、整层绘制如静态缓存瓦片层或图片层（`LayerCalls`）以及中断原因（`Reasons`，键为 `Break*` 常量：`tint`、`blend`、`mask`、`effect`、`filter`、`mirror`、`skew`、`unevenScale`、`alphaChange`、`shaderChange`、`lone` 和 `imageChange`）。`DrawCalls()`、`Sprites()`、`Batches()` 返回汇总值，`Atlas(n)`、`Mesh(n)`、`Single(reason)`、`Layer()` 与 `Break(reason)` 可供自定义绘制汇入同一计数器。`Draw` 只会累加计数，每帧绘制前调用一次 `Reset()` 即可获得每帧读数；稳态下每帧零分配，未设置时不改变渲染，在 `-tags release` 下编译为空操作。
