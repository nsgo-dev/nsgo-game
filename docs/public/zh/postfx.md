---
title: postfx
description: 在游戏视图上串联泛光、暗角、CRT 等着色器效果。
group: 2D 游戏
order: 46
---

`game/postfx` 让游戏的画布或像素缓冲依次经过融合后的着色器通道（pass）绘制，uniform 可随平台帧时钟播放动画。

用 `postfx.Over` 将效果链套在 `core.Canvas` 子树（精灵、瓦片地图、场景、灯光、粒子和文字）上，同时把 HUD 留在外面并保持子节点的布局与触控/指针输入不变。作用于整个表面用 `postfx.OverScreen`；游戏自己向 CPU 像素缓冲（`core.ImageSource.Pixels`）绘制时使用 `postfx.View`。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/postfx"
```

## 在游戏画布上运行效果链（`Over` 与 `OverScreen`）

`postfx.Over` 通过 `core.ShaderEffect` 包裹其 `Children`，让 `Input(pos)` 读取子节点绘制的内容。将 HUD 和菜单叠加层放在 `Over` 之外，这样受击闪屏、震屏、泛光或 CRT 曲屏只会影响游戏世界：

```go
var worldFX = postfx.MustCompile(postfx.ShakeEffect(), postfx.FlashEffect())

shake := postfx.NewShake(cx, postfx.ShakeConfig{Seed: 42})
flash := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0x38BDF8)})

return core.View{
	Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
	Children: []core.Node{
		postfx.Over{
			Chain:           worldFX,
			Uniforms:        []core.Uniforms{shake.Uniforms(), flash.Uniforms()},
			MaxSampleOffset: 8,
			Style:           full,
			Children:        []core.Node{worldCanvas},
		},
		hudOverlay,
	},
}
```

- **整个表面（`OverScreen`）**：在视图树中放置 `postfx.OverScreen{Chain: chain, Uniforms: uniforms}`，可通过 `core.ScreenEffect` 对整个窗口表面做后处理，适合转场或全局无障碍滤镜（例如 `ColorVisionEffect`）。
- **完整的 Kage 与附加纹理支持（`Textures` / `TexturesFunc`）**：`Over` 与 `OverScreen` 直接运行效果链编译好的 Kage 程序（`Chain.Program()`），凡是 `View` 能运行的效果链都可直接作用于画布子树或整个表面——包括非纹理内置效果、带纹理内置效果（`PaletteSwap`、`PaletteRamp`）、自定义 Kage 效果（`Compile`）以及混合它们的多通道融合链。`Effect.Texture` 会自动绑定到 `image1`–`image3`（`image0` 为捕获的子节点或表面）；可通过 `Over.Textures`/`Over.TexturesFunc` 或 `OverScreen.Textures`/`OverScreen.TexturesFunc` 按视图替换纹理而无需重新编译，自建 `core.ShaderEffect` 或 `core.ScreenEffect` 时可调用 `Chain.EffectImages`。设置 `OnError` 可接收着色器错误或不支持着色器的平台报错（`errors.ErrUnsupported`）。`nil` 或空效果链会使 `Program` 为 nil，避免不必要的离屏截屏。
- **采样外扩（`MaxSampleOffset`）**：需要读取邻近像素的通道（如 `ShakeEffect`、`Bloom` 或自定义模糊）会把离屏截图的边界向外扩展 `MaxSampleOffset` 点。`Chain.MaxSampleOffset(uniforms)` 会汇总各效果的 `Effect.MaxSampleOffset` 以及静态数值型的 `Amplitude`（`ShakeEffect`）和 `Radius`（`Bloom`），`Over` 和 `OverScreen` 会自动取不小于该值的结果。当 `Amplitude` 或 `Radius` 由动画节点驱动（例如 `NewShake`）时，请将 `Over.MaxSampleOffset` 或 `Effect.MaxSampleOffset` 设为峰值偏移。
- **目标平台与手机开销**：macOS、iOS、Windows、Linux、Android 和 Web 会对子树或表面截屏并在 GPU 上运行效果；HarmonyOS 与小程序目前不对着色器效果截屏，会原样显示子节点。每次子节点重绘都会分配并渲染一张离屏图像；在移动 GPU 上，应把 `Over` 限定在玩法画布而非整个界面、保持效果链简短，并在低画质预设下停用或跳过重效果。

[`examples/starburst`](../../../examples/starburst/README.md) 使用 `postfx.Over` 将 `ShakeEffect` 与 `FlashEffect` 套在 `sprite.Batch` 竞技场画布上，同时保持 HUD 独立且触控正常响应。

| 之前（关闭 `postfx.Over`） | 之后（Nova 时通过 `postfx.Over` 运行 `ShakeEffect` + `FlashEffect`） |
| --- | --- |
| ![未套用 postfx.Over 的 Starburst 竞技场画布](../../screenshots/postfx-over-starburst/before.png) | ![通过 postfx.Over 套用震屏与 Nova 闪屏后的 Starburst 竞技场画布](../../screenshots/postfx-over-starburst/after.png) |

## 编写效果

一个效果是用 Kage（Go 语法的着色器语言，见 `core.CompileShader`）写的片元程序。它定义 `Effect`，返回画面上某一点的预乘颜色，坐标以画面像素为单位、从左上角起算；用 `Input(pos)` 读取上一个通道，用 `InputSize()` 读取画面尺寸。第一个效果的 `Input` 读的就是画面本身：该点所在的像素，画面之外为透明。包级导出变量即效果的 uniform。

```go
const invert = `package main

// Amount is how far the colors turn, 0 to 1.
var Amount float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	turned := vec4(c.a-c.r, c.a-c.g, c.a-c.b, c.a)
	return c + (turned-c)*Amount
}
`

const smear = `package main

// Offset is how far to the right, in the frame's pixels, the second tap reads.
var Offset float

func Effect(pos vec2) vec4 {
	p := vec2(min(pos.x+Offset, InputSize().x-0.5), pos.y)
	return (Input(pos) + Input(p)) * 0.5
}
`
```

效果不能声明 `Input`、`InputSize`、`Texture`、`TextureSize` 或 `Fragment`，不能 import，只能通过 `Input` 读取画面（不能用 `image0At`），通过 `Texture(pos)` 和 `TextureSize()` 读取可选的附加纹理（每条效果链最多 3 个带纹理的效果，依次绑定到 `image1` 至 `image3`），以画面的像素为单位（不能用视图的 `rectSize` 或 `pixelScale`），也不能使用以 `__` 开头的名字（留给着色器编译器）或以 `p` 或 `P` 加数字和 `_` 开头的名字，后者留给效果链重命名各效果的声明。

## 串联效果

`Compile` 把多个效果融合成一个程序：第一个效果画在画面上，之后每个效果画在前一个之上。每个效果的 `Input` 调用前一个效果，因此所有通道在一次绘制中完成，中间不经过纹理。每段源码会先单独编译，所以报错会指明是哪个效果，并给出其源码中的行号和列号。

```go
var post = postfx.MustCompile(
	postfx.Effect{Name: "invert", Source: invert},
	postfx.Effect{Name: "smear", Source: smear},
)
```

- 每个效果保留自己的名字：两个效果可以都声明 `Amount`、辅助函数 `func blend` 或 `const half`，uniform 按效果分别设置。
- 在多个点读取输入的通道，会在每个点上重新运行它之前的所有通道：两次采样的通道叠在两次采样的通道之上，会读 4 次画面。把采样点多的通道放在前面，或保持效果链简短。
- `Compile()` 不传效果时按原样绘制画面。`Chain.Source` 返回融合后的程序，相同效果得到相同源码。

## 绘制游戏视图

`postfx.View` 是一个以画面为图像、拉伸填满自身方框的 `core.Shader`。要得到方形像素，让方框与画面宽高比一致，就像 `screen.Viewport` 摆放虚拟画布那样。`Uniforms` 按效果链顺序存放每个效果的取值；`FrameFunc` 与 `UniformsFunc` 跟随信号变化。

```go
frame := image.NewRGBA(image.Rect(0, 0, 320, 180))
version := core.NewSignal(cx, uint64(0))
// 每帧：先画进 frame，再 version.Set(version.GetUntracked() + 1)。

return postfx.View{
	Chain:     post,
	FrameFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame, Version: version.Get()} },
	Uniforms:  []core.Uniforms{{"Amount": 0.6}, {"Offset": 1}},
	Style:     core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

`Chain` 为 nil 时按原样绘制画面。自己构建 `core.Shader` 时，可用 `Chain.Uniforms` 把各效果的 uniform 映射到程序中的名字；效果未声明的名字会导致 panic。

## 随帧时钟播放动画

设为 `core.AnimatedNode` 的 uniform 会跟随平台帧时钟变化，每帧无需提交。`Clock(cx, period)` 返回一个以秒计数的值，从 0 增长到 `period` 后再从 0 开始；由于值会跳回 0，请选择让效果恢复初始外观的周期。

```go
pulse := postfx.Clock(cx, 2*time.Second)
postfx.View{Chain: post, Frame: src, Uniforms: []core.Uniforms{{"Amount": pulse}, {"Offset": 1}}}
```

其他节点同样可用，例如玩家受击时启动的 `core.Timing`。偶尔才变化的值可以来自 `UniformsFunc`，代价是每次变化一次提交。

## 泛光

`Bloom()` 返回一个现成的效果，在一个通道内让画面的高光发光，通道之间不经过纹理：它在每个点上叠加该点及其周围 16 个点处输入的高亮部分，这 16 个点分布在半径一半处的内环和半径处的外环上。它的 uniform 有：`Threshold`，0 到 1 的亮度，高于它的像素才发光，超出这个范围时取范围内最接近的值；`Intensity`，叠加多少光晕，0 或更小（默认 0）时原样输出输入，1 到 2 是很强的泛光，大于 1000 时按 1000 处理；`Radius`，光晕以画面像素计能扩散多远。

```go
post := postfx.MustCompile(postfx.Bloom(), postfx.Effect{Name: "invert", Source: invert})
postfx.View{Chain: post, Frame: src, Uniforms: []core.Uniforms{{"Threshold": 0.6, "Intensity": 1.5, "Radius": 4}}}
```

- 光晕是叠加的光：颜色保持预乘，高光附近的半透明像素会变得更不透明。
- `Threshold` 比较的是预乘颜色的亮度，因此半透明像素的发光程度与其 alpha 成正比：alpha 为一半的白色亮度为 0.5，达不到 0.6 的阈值。
- 每个点会读取输入 17 次，而效果链会在每个读取点上重新运行它之前的效果，因此把 `Bloom` 放在最前面，或放在只读取一次输入的效果之后。
- 它近似的是模糊后的高亮通道：半径较大时光晕呈柔和的星形，而不是平滑的圆盘。`Radius` 保持在画面的几个像素以内，想要脉动效果就给 `Intensity` 做动画。
- `Bloom` 自带 `Reference`，因此包含它的效果链可以在无头环境下绘制参考图。

## CRT 与扫描线

`CRT()` 返回一个现成的效果，在一个通道内将画面弯曲到显像管曲面上，并沿曲面绘制水平扫描线。它的 uniform 有：`Curvature`，桶形畸变强度，0 或更小（默认 0）或 NaN 保持画面平直，0.1 到 0.3 是常见的 CRT 弯曲度，大于 4 时按 4 处理；`Scanlines`，0 到 1，扫描线之间暗带的变暗程度，0 不改变亮度，1 使暗带全黑，超出 0 到 1 时取范围内最接近的值；`Lines`，画面高度上的扫描线条数，0 或更小（默认 0）时按画面的像素行数每行画一条扫描线，大于 16384 时按 16384 处理。

```go
post := postfx.MustCompile(postfx.Bloom(), postfx.CRT(), postfx.VignetteEffect())
postfx.View{
	Chain:    post,
	Frame:    src,
	Uniforms: []core.Uniforms{{"Threshold": 0.6, "Intensity": 1.2, "Radius": 3}, {"Curvature": 0.25, "Scanlines": 0.35}},
	Style:    core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

- 只设 `Curvature` 不设 `Scanlines` 时只弯曲画面；只设 `Scanlines` 不设 `Curvature` 时绘制平直扫描线；两者都为 0 或更小时原样输出输入。
- 四条边的中点仍紧贴画面边界，四角向内收拢到不透明的黑色边框中。屏幕内部扫描线只压暗 RGB 并保留每个像素的 alpha，颜色保持预乘。
- `Lines` 为 0 时每像素行一条扫描线，在视图放大画面（2 倍或更高）时呈明暗交替的条纹；以 1:1 尺寸绘制画面时，把 `Lines` 设为画面高度的一半或更小。
- 每个点最多读取输入一次，因此 `CRT` 可以放在 `Bloom` 等多次采样通道之后而不会放大其采样次数；需要四角压暗时可以再串联 `VignetteEffect`。
- `CRT` 自带 `Reference`，因此包含它的效果链可以在无头环境下绘制参考图。

## 镜头畸变、色差与胶片颗粒

本包提供三个用于相机镜头与胶片质感收尾的效果，均自带 CPU `Reference`、支持在 `Over` 与 `OverScreen` 中运行，并支持动画 uniform（`core.AnimatedNode`）：

| 效果 | Uniform | 绘制内容 |
| --- | --- | --- |
| `LensDistortionEffect()` | `K1`、`K2`、`Scale` | 以画面中心为原点的径向 Brown–Conrady 畸变 `r' = r*(1 + K1*r^2 + K2*r^4) / Scale`，其中 `r` 按半对角线长度归一化。正值 `K1`/`K2` 为桶形畸变，负值为枕形畸变（NaN 视为 0，超出 `-16..16` 会截断）；`Scale`（0 及以下或 NaN 视为 1，超出 `1/16..16` 会截断）缩放采样画面：大于 1 时放大（设为 `1 + K1 + K2` 即可隐藏桶形畸变留下的透明四角），小于 1 时缩小。画面外采样按 `Input` 规则读作透明。每像素读取 1 次 `Input`。 |
| `ChromaticAberrationEffect()` | `Amount`、`Center` | 径向分通道色差：红通道采样于 `center + d*(1 + Amount*r^2)`，绿通道保持在 `pos` 不偏移，蓝通道采样于 `center + d*(1 - Amount*r^2)`。`Amount` 表示四角处相对半对角线的偏移比例，`Center` 为 `[0, 1]` 归一化 `vec2` 光学中心（为 `(0, 0)` 或非有限值时默认 `(0.5, 0.5)` 即画面中心）。保留像素 alpha 并将 RGB 裁剪到 `[0, alpha]`，颜色保持预乘。每像素读取 3 次 `Input`。 |
| `FilmGrainEffect()` | `Strength`、`Size`、`Seed`、`Frame` | 在非预乘 RGB 上叠加确定性零均值亮度噪声后再重新预乘，保留像素 alpha。`Strength` 裁剪到 `[0, 1]`（0 或 NaN 原样透传），`Size` 为以画面像素计的颗粒单元尺寸（默认 1），`Seed` 与 `Frame` 确定性控制噪点图案。哈希基于严格小于 `2^24` 的 float32 精确整数运算、`floor` 与 2 的幂取模 `mod`（不使用 `fract(sin(x))`），保证 GPU 着色器与 CPU `Reference` 严格一致。每像素读取 1 次 `Input`。 |

```go
post := postfx.MustCompile(
	postfx.LensDistortionEffect(),
	postfx.ChromaticAberrationEffect(),
	postfx.VignetteEffect(),
	postfx.FilmGrainEffect(),
)
postfx.View{
	Chain: post,
	Frame: src,
	Uniforms: []core.Uniforms{
		{"K1": 0.08, "K2": 0.02, "Scale": 1.1},
		{"Amount": 0.004},
		{"Strength": 0.5, "Radius": 0.55, "Softness": 0.4},
		{"Strength": 0.06, "Size": 1.5, "Seed": 7, "Frame": frameIndex},
	},
	Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

- **融合效果链中的采样次数**：与 `Bloom` 一样，`ChromaticAberrationEffect` 每像素读取输入 3 次，在融合效果链中会成倍放大它之前所有通道的采样次数，因此应放在最前面或单次采样通道（如 `LensDistortionEffect`）之后，不要放在 `Bloom` 等多次采样通道之后。`LensDistortionEffect` 与 `FilmGrainEffect` 每像素都只读取 1 次输入。
- 场景文件可在 `environment.lens` 下配置全部四个镜头收尾通道（`distortion`、`chromaticAberration`、`vignette`、`grain`），并通过 `scenemodel.Environment.LensChain(frame)` 构建效果链（[scene3d](scene3d.md#场景环境镜头效果)）。
## 暗角、闪屏与震屏

本包自带三个效果及其 `Reference` 函数，因此由它们组成的效果链可以绘制参考图。每个函数都返回一个新的 `Effect`，可直接放进效果链。

| 效果 | Uniform | 绘制内容 |
| --- | --- | --- |
| `VignetteEffect()` | `Strength`、`Radius`、`Softness`、`Color` | 让画面边缘偏向 `Color`（未给出时为黑色），保留每个像素的 alpha。距离从中心的 0 到四角的 1，在画面像素中呈圆形；边缘从 `Radius` 处开始变色，在 `Softness` 的距离内平滑过渡到底，程度由 `Strength`（0 到 1）决定。 |
| `FlashEffect()` | `Amount`、`Color` | 按 `Amount`（0 到 1）让整个画面偏向不透明的 `Color`。 |
| `ShakeEffect()` | `Amplitude`、`Time`、`Frequency`、`Phase` | 让画面在每个方向上最多移动 `Amplitude` 像素，按 `Time`（秒）每秒摆动 `Frequency` 次，起点由四个 `Phase` 角度决定；移出画面的地方读取画面边缘。偏移不是有限值或达到 1e30 像素时，画面保持不动。uniform 为普通数值时，`ShakeOffset` 在 Go 中给出同样的偏移。 |

未给出的 uniform 为 0，因此每个效果在设置前都按原样绘制画面。把震屏放在最前面，让后面的通道画在移动后的画面上，闪屏放在最后：

```go
post := postfx.MustCompile(postfx.ShakeEffect(), postfx.VignetteEffect(), postfx.FlashEffect())
```

`NewFlash` 和 `NewShake` 让闪屏和震屏的 uniform 随帧时钟变化，每帧无需提交。`Trigger` 启动一次效果，并替换仍在进行的那次；`Stop` 立即结束它：

- `Flash.Trigger(peak, fade)` 把 `Amount` 设为 `peak`，并在 `fade` 时间内缓出淡到 0。
- `Shake.Trigger(amplitude, d)` 设置 `Amplitude`，并在 `d` 时间内缓出衰减到 0，同时 `Time` 从 0 开始计时。每次触发从 `ShakeConfig.Seed` 取下一组四个相位，因此用同一个种子回放时震动完全相同。`ShakeConfig.Frequency` 为 0 时取 12。

```go
assist := a11y.NewAssist(cx, "")
flash := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xffffff), ReduceMotion: assist.ReduceMotion})
shake := postfx.NewShake(cx, postfx.ShakeConfig{Seed: 42, ReduceMotion: assist.ReduceMotion})
vignette := core.Uniforms{"Strength": 0.8, "Radius": 0.4, "Softness": 0.6}

onHit := func() {
	flash.Trigger(0.7, 300*time.Millisecond)
	shake.Trigger(6, 400*time.Millisecond)
}

return postfx.View{
	Chain:     post,
	FrameFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame, Version: version.Get()} },
	Uniforms:  []core.Uniforms{shake.Uniforms(), vignette, flash.Uniforms()},
	Style:     core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

闪屏和震屏遵循减弱动态效果设置：`ReduceMotion` 返回 true 时，`Trigger` 什么也不做并返回 false。可传入 `a11y.Assist` 的 `ReduceMotion`，它优先采用玩家的选择，否则跟随平台设置；`ReduceMotion` 为 nil 时读取平台设置。峰值、幅度或时长不大于 0 时同样不会启动，也不影响正在进行的那次：要结束它请用 `Stop`，这与 `tilemap.Camera.Shake` 不同，后者的强度为 0 时会取消震动。

### 光敏安全

一秒内超过三次的闪烁，或高饱和红色的闪烁，可能诱发光敏性癫痫（WCAG 2.3.1、XAG 118），因此 `Flash` 遵守以下限制：

- `Trigger` 在作用域时钟的任意一秒内最多运行 `MaxFlashesPerSecond`（3）次，超出时返回 false。除非 `FlashConfig.Limiter` 指定，每个 `Flash` 都有自己的 `FlashLimiter`：同一画面的所有全屏闪屏共享一个，才能合计不超过限制。`FlashLimiter.MaxPerSecond` 可调低限制；为 0 或大于 3 时按 3 处理。
- 若上一次闪屏（同一 `Flash` 或其共享 `FlashLimiter` 上的其他闪屏）仍在淡出时再次 `Trigger`，峰值会按剩余淡出比例压低（最多降低 50%），避免连续命中叠加出刺眼的亮度尖峰；调用 `Stop` 会立即清除活动淡出状态。
- `NewFlash` 会把高饱和红色的 `Color`（红色占红、绿、蓝之和的 80% 或以上）去饱和为相对亮度相同的灰色。
- `FlashConfig.ReduceFlashes` 返回 true 时，闪屏以低对比度染色运行：峰值不超过 `ReducedFlashPeak`（0.2），淡出时长不短于 `ReducedFlashFade`（100 毫秒）。可传入 `a11y.Assist` 的 `ReduceFlashes`，即玩家的“减弱闪烁”设置，它与减弱动态效果相互独立。

```go
flashes := &postfx.FlashLimiter{}
hit := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xffffff), ReduceMotion: assist.ReduceMotion, ReduceFlashes: assist.ReduceFlashes, Limiter: flashes})
lightning := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xd8e8ff), ReduceMotion: assist.ReduceMotion, ReduceFlashes: assist.ReduceFlashes, Limiter: flashes})
```

## 调色板替换

本包提供两个通过调色板纹理映射颜色的现成效果，调色板绑定在 `Effect.Texture` 上，由着色器通过 `Texture(pos)` 和 `TextureSize()` 读取。两者都自带 `Reference`，只要调色板带有 `Pixels` 或 PNG `Data`，包含它们的效果链即可在无头环境下绘制参考图。

- `PaletteSwap(palette)` 按颜色键替换：第 `0` 行存放最多 256 个源颜色（透明格会被跳过），从第 `0` 行到第 `height - 1` 行的每一行都是一套目标调色板。它的 uniform 有：`Amount`，0 到 1（0 或更小、即默认值时原样透传输入）；`Row`，从 `0` 到 `height - 1`，小数会在相邻两行之间线性混合；`Tolerance`，非预乘 RGB 各通道允许匹配第 `0` 行源颜色的最大差值，不大于 `0.002/alpha`（含默认值 0）时按精确的 8 位颜色匹配，更大的值会按欧氏 RGB 距离选取最近的匹配键，设为 `1` 则把所有非透明颜色映射到最近的键。未匹配的颜色和透明像素保持不变。
- `PaletteRamp(palette)` 按像素非预乘颜色的 Rec. 709 亮度映射到任意宽度的由暗到亮调色板行（黑对应第 `0` 列，白对应第 `width - 1` 列），uniform 为 `Amount`（0 到 1）和 `Row`（0 到 `height - 1`，小数在相邻行之间混合）。

`PaletteImage(rows...)` 可用多行 `core.Color` 构造预乘 `*image.RGBA` 调色板纹理：

```go
pal := postfx.PaletteImage(
	[]core.Color{core.RGB(0xd03030), core.RGB(0xf0c030), core.RGB(0x3060d0)}, // 第 0 行：源颜色键
	[]core.Color{core.RGB(0x40c8f0), core.RGB(0xe0f8ff), core.RGB(0x205090)}, // 第 1 行：冰霜配色
	[]core.Color{core.RGB(0x8838c8), core.RGB(0xb8f040), core.RGB(0x386030)}, // 第 2 行：剧毒配色
)
post := postfx.MustCompile(postfx.PaletteSwap(core.ImageSource{Pixels: pal, Version: 1}))

return postfx.View{
	Chain:    post,
	Frame:    src,
	Uniforms: []core.Uniforms{{"Amount": 1, "Row": 1}},
}
```

- 颜色保持预乘：命中像素的 alpha 会乘到目标调色板条目的预乘颜色上，因此半透明精灵会保留自身 alpha，调色板条目本身也可以是半透明或透明的。
- 把 `Amount` 或 `Row` 设为 `core.AnimatedNode`，即可随平台帧时钟平滑淡入或在调色板之间过渡，无需重新上传纹理。
- 如需在视图上动态更换效果纹理而不重新编译效果链，可在 `View`、`Over` 或 `OverScreen` 上设置 `Textures` 或 `TexturesFunc`（自建 `core.Shader` 时用 `Chain.Images`，自建 `core.ShaderEffect`/`core.ScreenEffect` 时用 `Chain.EffectImages`，无头测试中用 `Chain.ReferenceWithTextures`）。

## 色觉滤镜

`ColorVisionEffect(mode, severity, correct)` 返回一个现成的帧后处理效果：当 `correct == false` 时按与 `a11y.Simulate` 相同的线性 RGB Viénot/Brettel/Machado 矩阵模拟色觉缺陷；当 `correct == true` 时执行达尔顿矫正（daltonization），将缺失的色度对比转移到玩家可分辨的通道。支持 `ColorVisionNone`、`ColorVisionProtanopia`、`ColorVisionDeuteranopia`、`ColorVisionTritanopia`、`ColorVisionHighContrast`（矫正时围绕中灰增强 sRGB 明暗对比，模拟时原样透传）与 `ColorVisionAchromatopsia`（模拟时只保留 Rec. 709 亮度，矫正时原样透传）。

```go
// 直接从 a11y.Assist 读取玩家的色盲模式与强度：
var passes []postfx.Effect
passes = append(passes, postfx.Bloom())
if cvd, ok := assist.ColorVisionFilter(); ok {
	passes = append(passes, cvd)
}
post := postfx.MustCompile(passes...)
```

- `severity` 裁剪到 `[0, 1]`（NaN 视作 `0`）。当 `mode` 为 `ColorVisionNone` 或 `severity <= 0` 时，效果原样透传输入。
- `ColorVisionMatrix(mode, severity, correct)` 直接返回 3×3 线性 RGB 矩阵；中性灰在所有缺陷模式下保持不变，像素的预乘 alpha 完整保留。
- 每个输出点仅读取一次输入，因此 `ColorVisionEffect` 可以放在 `Bloom` 等多次采样通道之后而不会放大采样次数，并自带与 `a11y.Simulate` 一致的 CPU `Reference` 供无头测试验证。

## 参考图

无头测试没有 GPU，因此 `Chain.Reference(frame, width, height, uniforms)` 用各效果的 `Reference` 函数在 CPU 上绘制效果链，使用 `View` 会设置的各效果 uniform，并像 GPU 一样把每个输出像素的中心映射到画面上。`Float` 读取数值 uniform，未给出的 uniform 为 0，与 GPU 一致。将结果与 `gametest` 的 golden PNG 比较：

```go
invertRef := func(in postfx.Input, u core.Uniforms, x, y float64) [4]float64 {
	c, amount := in.At(x, y), postfx.Float(u, "Amount")
	for k := range 3 {
		c[k] += (c[3] - 2*c[k]) * amount
	}
	return c
}
chain := postfx.MustCompile(postfx.Effect{Source: invert, Reference: invertRef}, ...)
got, err := chain.Reference(frame, 640, 360, []core.Uniforms{{"Amount": 0.6}, {"Offset": 1}})
```

有效果缺少 `Reference`、uniform 不是该效果声明的、或 uniform 设为动画节点（例如 `Clock` 的返回值，其值只有平台知道）时，`Reference` 返回错误；这时请传入要绘制的具体数值。

[`examples/features/effects-chain`](../../../examples/features/effects-chain/README.md) 串联 `VignetteEffect` 与 `FlashEffect`，不用任何素材即可绘制它们的参考图。

## 多通道管线（`Pipeline`）

将 `Effect.Barrier` 设为 `true`（第 0 个效果之后）或将 `Effect.ResolutionScale` 设在 `(0, 1]` 内，会把效果链切分为多个离屏渲染通道，而不是把所有通道融合进单个着色器。跨通道屏障串联两个 N 次采样的通道只需 `2N` 次采样，而不是融合后的 `N^2` 次，且每个阶段拥有独立的 3 个附加纹理槽位。未请求屏障且缩放为 1 的效果链保持原有的零开销单通道融合行为。

使用 `CompilePipeline` / `MustCompilePipeline`（或 `NewPipeline(chain)`）即可通过可复用的 `core.OffscreenCanvas` 中间目标与 `Drawing.DrawShader` 运行多通道阶段，并在 `Pipeline.Reference` 中通过中间 `*image.RGBA` 缓冲保证 CPU 像素一致：

```go
blurH := postfx.BlurEffect()
blurV := postfx.BlurEffect()
blurV.Barrier = true

pipe := postfx.MustCompilePipeline(blurH, blurV)
defer pipe.Dispose()

uniforms := []core.Uniforms{
	{"Radius": float32(6), "Direction": []float32{1, 0}},
	{"Radius": float32(6), "Direction": []float32{0, 1}},
}
pipe.Draw(d, frameSrc, bounds, uniforms, nil)
```

- `Pipeline.Dispose()` 具有幂等性，会释放缓存的离屏目标元数据；输出 `bounds` 尺寸变化时会保持目标 ID 不变并就地更新中间目标尺寸。
- 在关闭着色器编译的构建（`nsgo_noshader`）下，`Compile` 会使 `Program()` 为 nil，`Reference` 仍可正常使用，`Pipeline.Draw` 会平滑回退而不记录着色器操作。

## 可分离高斯模糊与 Dual-Kawase 模糊

- `BlurEffect()` 沿 `Direction`（默认 `[1, 0]`）执行 13 采样点一维可分离高斯模糊，半径由 `Radius`（像素，裁剪到 `[0, 64]`；`0` 或非有限值为恒等透传）控制。
- `KawaseDownEffect()` 与 `KawaseUpEffect()` 分别执行对称降采样与 9 采样点帐篷滤波升采样 Dual-Kawase 通道，由 `Offset`（裁剪到 `[0, 64]`）控制。
- `BlurPasses(cfg)` 与 `NewBlurPipeline(cfg)` 根据 `BlurConfig{Mode, Radius, Passes, ResolutionScale}` 构造带通道屏障的多通道高斯（`BlurGaussian`）或 Dual-Kawase 金字塔（`BlurKawase`）管线。

## 多通道 Mip 链泛光（`BloomPipeline`）

`NewBloomPipeline(cfg)` / `MustNewBloomPipeline(cfg)` 实现真正的多通道 2D Mip 链泛光：高光阈值提取（`BloomExtractEffect`）→ Dual-Kawase 降采样模糊金字塔（`KawaseDownEffect`）→ 帐篷滤波升采样累加（`BloomUpsampleEffect`）→ 双线性叠加合成回原始画面（`BloomCompositeEffect`）。

```go
bloom := postfx.MustNewBloomPipeline(postfx.DefaultBloomConfig())
defer bloom.Dispose()

bloom.Draw(d, frameSrc, bounds)
```

- 可配置 `Threshold`、`SoftKnee`、`Intensity`、`Radius`、`Scatter` 与 `MipLevels`（`1..6`，默认 `4`）。调用 `SetConfig` 可在不重新编译着色器的情况下更新运行参数；`Intensity <= 0` 或 `NaN` 时原样输出画面。
- 原有的单通道 `Bloom()` 保持向后兼容，适合无需屏障的融合效果链。

## 颜色矩阵与 LUT 调色

- `ColorMatrixEffect()` 执行 4×5 非预乘 RGBA `ColorMatrix` 变换，同时正确保持预乘 alpha 并支持 `Amount`（`[0, 1]`）混合。可用 `IdentityColorMatrix`、`BrightnessColorMatrix`、`ContrastColorMatrix`、`SaturationColorMatrix`、`HueRotateColorMatrix`、`GrayscaleColorMatrix`、`SepiaColorMatrix`、`InvertColorMatrix` 构造矩阵，用 `ColorMatrix.Mul` 组合，并通过 `ColorMatrix.Uniforms()` 或 `UniformsWithAmount` 打包 uniform。
- `ColorLUTEffect(lut)` 支持 2D 水平条带 LUT（`N*N x N`，如 `256x16` 或 `1024x32`）以及方形 Hald CLUT（`L^3 x L^3`，如 `64x64` 或 `512x512`），执行精确三线性插值并由 `Intensity`（`[0, 1]`）混合。可用 `ValidateColorLUT`、`IdentityStripLUT` 与 `IdentityHaldLUT` 校验或生成 LUT；空或非法尺寸的 LUT 会安全透传输入画面。

## 读取屏幕的扭曲区域（`DistortionEffect`）

`postfx.NewDistortion` 保存有界的 `DistortRegion`，支持冲击波（`DistortRing`）、热浪（`DistortNoise`）、法线贴图折射（`DistortNormal`）与水面/镜像反射带（`DistortMirror`）。`Set` 会确定性复制并限制区域数量，不会修改模拟状态。

`DistortionEffect(d)` 在单个 Kage 通道中消费最多 `MaxDistortionRegions`（16）个区域，带 UV 边界裁剪与 CPU `Reference` 一致性，其 `Center`、`Radius`、`Width` 与 `Strength` 均以 `InputSize()` 画面像素为单位。每帧传入 `d.Uniforms(timeSec)`（若法线贴图变化，同时通过 `Textures` / `TexturesFunc` 传入 `d.Texture()`）：

```go
dist := postfx.NewDistortion(4)
dist.Set([]postfx.DistortRegion{
	{Kind: postfx.DistortRing, Center: core.Point{X: 160, Y: 90}, Radius: 36, Width: 10, Strength: 6},
	{Kind: postfx.DistortMirror, Center: core.Point{X: 160, Y: 140}, Width: 40, Strength: 1.5},
})
chain := postfx.MustCompile(postfx.DistortionEffect(dist))
```
