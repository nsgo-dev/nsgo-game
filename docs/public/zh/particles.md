---
title: particles
description: 用 YAML 发射确定性的 2D 和 3D 粒子。
group: 2D 游戏
order: 44
---

`game/particles` 提供由固定种子驱动的确定性 2D 与 3D 粒子发射器：2D `Emitter` 将所有存活粒子合批为每个发射器单次 `core.Drawing.DrawVertices` 调用，3D `Emitter3D` 与 `GPUParticles3D` 通过单次实例化 `gpu.View` 调用高效绘制。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/particles"
```

两个配置和 `Seed` 完全相同、且按相同 `dt` 步进的发射器，会生成逐比特完全一致的粒子状态与绘制指令。

## 配置 Emitter

为 `Emitter` 指定图集 `Atlas`、帧列表 `Frames`、发射形状、运动参数和生命周期曲线：

```go
fire := &particles.Emitter{
	Atlas:        fxAtlas,
	Frames:       []sprite.Frame{fxAtlas.Frames["spark_0"], fxAtlas.Frames["spark_1"]},
	X:            160,
	Y:            120,
	Shape:        particles.Circle(6),
	Rate:         45, // 每秒发射粒子数
	MaxParticles: 128,
	LifetimeMin:  300 * time.Millisecond,
	LifetimeMax:  700 * time.Millisecond,
	SpeedMin:     20,
	SpeedMax:     65,
	AngleMin:     -math.Pi * 0.75,
	AngleMax:     -math.Pi * 0.25,
	GravityY:     -30, // 向上飘升
	SizeCurve: particles.FloatCurve{
		{T: 0, Value: 0.6},
		{T: 0.3, Value: 1.2},
		{T: 1, Value: 0},
	},
	AlphaCurve: particles.FloatCurve{
		{T: 0, Value: 1},
		{T: 1, Value: 0},
	},
	Seed: 42,
	Z:    20,
}
```

在 `gameloop.Loop.Update` 中更新，在 `core.Canvas.Draw` 中绘制：

```go
// 在 Loop.Update 中：
fire.Update(dt)

// 在 Canvas.Draw 中：
fire.Draw(d)
```

- `MaxParticles <= 0` 时默认为 `256`。
- `LifetimeMin` 和 `LifetimeMax` 均为 `0` 时默认为 1 秒。
- `AngleMin` 与 `AngleMax` 以 `+X` 为起点顺时针计量（弧度）。
- `InitialRotationMin`/`Max` 与 `RotationSpeedMin`/`Max` 控制初始角度与角速度（弧度 / 弧度每秒）。
- `GravityX` 与 `GravityY` 是世界空间的加速度：旋转过的 `SpaceLocal` 发射器的粒子仍朝同一方向下落。

## 发射形状

`Emitter.Shape` 控制新粒子相对于 `(X, Y)` 的出生位置：

| 形状 | 分布方式 |
| --- | --- |
| `Point()` | 精确出生在 `(X, Y)`（`Shape` 的零值）。 |
| `Circle(radius)` | 在以 `(X, Y)` 为圆心、半径为 `radius` 的圆盘内均匀分布。 |
| `Ring(radius)` | 在半径为 `radius` 的圆周上均匀分布。 |
| `Annulus(innerRadius, outerRadius)` | 在 `innerRadius` 与 `outerRadius` 构成的圆环面积内均匀分布（`innerRadius <= 0` 时等价于 `Circle(outerRadius)`）。 |
| `Rect(width, height)` | 在以 `(X, Y)` 为中心的 `width × height` 矩形内均匀分布；调用 `.Outline()` 按边长加权沿四边轮廓发射。 |
| `Line(length)` | 在以 `(X, Y)` 为中心、长度为 `length` 的水平线段上均匀分布（随 `Emitter.Rotation` 或 `Shape.Rotation` 旋转）。 |
| `Points(points)` / `PointsWithNormals(points, normals)` | 从显式局部 2D 点集（及可选的径向外法线）中均匀选取出生位置。 |
| `ImageMask(img, alphaThreshold)` / `ImageMaskOutline(img, alphaThreshold)` / `ImageMaskFromFS(fsys, path, alphaThreshold, outline)` | 将 PNG/JPEG/WebP 图像的不透明像素（`alpha >= alphaThreshold`，0 默认 0.5）或轮廓边界像素烘焙为居中的确定性点集。 |

`Circle`、`Ring` 与 `Annulus` 支持从局部 `+X` 起计量的 `.Arc(radians)`（范围 `(0, 2π]`）。所有 2D `Shape` 均支持局部 `Offset`、`Rotation`（弧度，屏幕顺时针）与 `Scale`（零值表示 `(1, 1)`），在 `Emitter.Rotation` 与 `(X, Y)` 之前仅作用于出生位置与形状外法向。将 `Emitter.AngleMode` 设为 `AngleModeRadial`（`angleMode: radial`）可将 `[AngleMin, AngleMax]` 叠加到出生位置的径向外方向上。可通过 `Kind()`（`"point"`、`"circle"`、`"ring"`、`"rect"`、`"line"`、`"points"`、`"image"`）、`Radius()`、`InnerRadius()`、`Width()`、`Height()`、`Length()`、`ArcAngle()`、`Points()`、`PointNormals()`、`ImagePath()`、`AlphaThreshold()`、`IsOutline()` 与 `MaskPoints()` 读取已有 `Shape` 的参数。`WithInnerRadius(r)` 返回内半径改为 `r` 的圆形或环形，并保持原有类型，与 YAML 中带 `innerRadius` 的 `circle` 加载结果一致。

## 生命周期曲线

曲线按粒子归一化年龄 `t = Age / Lifetime`（`[0, 1]`）在按 `T` 排列的控制点之间插值：

- **`SizeCurve`（`FloatCurve`）**：生命周期内的等比缩放（空曲线恒为 `1`），可搭配 `ScaleMin`/`ScaleMax`（2D 逐粒子缩放倍数）与 `SizeCurveMax`（双曲线随机插值）。
- **`AlphaCurve`（`FloatCurve`）**：生命周期内的不透明度（空曲线恒为 `1`），可搭配 `AlphaCurveMax`。
- **`RotationCurve`（`FloatCurve`）**：生命周期内叠加的旋转弧度（空曲线恒为 `0`），可搭配 `RotationCurveMax`。
- **`ColorCurve`（`ColorCurve`）**：RGBA 颜色插值并写入 `Particle.Color`（空曲线恒为不透明白色）。`Draw` 用颜色的 RGB 为每个粒子的精灵着色，并将其 alpha 通道与 `AlphaCurve` 相乘。可选的 `StartColor`（`ColorCurve`）在出生时对每个粒子随机采样一次渐变点，并与 `ColorCurve`（2D）或 `Color`/`ColorCurve`（3D）逐分量相乘。
- **逐控制点缓动（`Ease CurveEase`）**：每个 `FloatStop` 与 `ColorStop` 均支持可选的 `Ease`（默认 `EaseLinear`，可选 `EaseStep`、`EaseSmooth`、`EaseIn`、`EaseOut`；YAML 为 `ease: linear|step|smooth|easeIn|easeOut`），作用于从该控制点开始的线段。
- **随时间变化的发射率（`RateCurve`、`RateCurveDuration`）**：在 2D `Emitter` 或 3D `Emitter3D` / `GPUEmitter3D` 上同时设置两者后，实际发射率为 `Rate * max(0, RateCurve.At(elapsed / RateCurveDuration))`，超出 `RateCurveDuration` 后保持末点值，并与任何 `"rate"` 效果参数绑定相乘。

```go
glow := particles.ColorCurve{
	{T: 0, Color: core.RGBA(0xffd166, 1)},
	{T: 1, Color: core.RGBA(0xef476f, 0)},
}
```

## 爆发发射、读取与重置

对于爆炸、拾取金币或落地扬尘等一次性特效，保持 `Rate: 0` 并按需调用 `Burst(count)`：

```go
sparks.X, sparks.Y = hit.X, hit.Y
sparks.Burst(24) // 立即发射，最多到 MaxParticles 上限
```

对于定时或周期性爆发，可配置 `Bursts`（`[]Burst`，YAML 键为 `bursts`），设置 `Time`（从启动或重置起的延迟）、`Count`（每次触发最少发射的粒子数）、可选 `CountMax`（在 `[Count, CountMax]` 闭区间内均匀随机取整）、`Cycles`（`0` 或 `1` 表示触发一次，`> 1` 表示固定重复次数，`< 0` 表示无限循环）、`Interval`（各次循环间隔）以及可选 `Probability`（`0` 或 `1` 总是触发，`(0, 1)` 每次按概率掷骰，被跳过的触发仍计入 `Cycles`）。`Update(dt)` 按确定性时序触发到期爆发，`ReloadConfig` 会更新爆发计划而不清除存活粒子，`Clear()` / `Reset()` 会重置爆发计时。

设置 `Overflow`（`overflow: drop|killOldest`）可控制达到 `MaxParticles` 时的溢出策略：`OverflowDrop`（默认）在满员时丢弃新粒子，而 `OverflowKillOldest` 会静默回收最老的存活粒子腾出空间，不触发死亡事件或死亡子发射器。若需在不移动发射器的情况下按需覆盖单次发射参数，可调用 `Emitter.Emit(count, EmitParams{...})`（或 3D 的 `Emitter3D.Emit` / `GPUEmitter3D.Emit` / `SimulatedEmitter3D.Emit` 配合 `EmitParams3D`），按次覆盖位置（`HasPosition`）、速度（`HasVelocity`）、`Color`、`Size` 或 `Lifetime`，同时遵守 `Shape`、`MaxParticles`/`Overflow`、层级预算与 `ReduceFlashes`。

对于频闪式粒子发射器，可将 `assist.ReduceFlashes` 接入 `Emitter.ReduceFlashes`（或 `Emitter3D.ReduceFlashes`）：当其返回 true 时，定时爆发和手动 `Burst` 在任意滚动的一秒模拟时间内最多触发 `MaxReducedBurstsPerSecond`（3）次，粒子与拖尾的透明度限制在 `ReducedFlashAlpha`（0.25）以内，粒子与拖尾中的高饱和红色（`R/(R+G+B) >= 0.8`）会去饱和为同等相对亮度的灰色。子发射器（含多层嵌套）未单独设置时会继承父发射器的 `ReduceFlashes`。

`*Emitter` 的其他方法：

- `Count()`：返回当前存活的粒子数。
- `Particles()`：按生成顺序返回存活粒子 `[]Particle`（复用内部切片，需要保留快照请自行复制）。
- `Clear()`：清除全部存活粒子并重置发射累加器，但保留当前 PRNG 状态。
- `Reset()`：清除全部存活粒子并按 `Seed` 重新播种，以便完全复现后续发射。

## 用 YAML 编写发射器定义

发射器的配置可以放在 YAML 文件里，人和工具都能以文本形式编辑和审阅。键名是 `Config` 字段名的小驼峰形式，`version: 1` 写在最前面，取零值的字段省略不写。少数字段即使是默认值也总会写出：`space` 和 `shape`，子发射器的 `trigger` 和 `config`（其中的 `space` 和 `shape` 也会写出），以及存在 `collision` 块时的 `collision.mode`：

```yaml
version: 1
x: 160
y: 120
space: world
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
gravityY: -30
sizeCurve:
  - t: 0
    value: 0.6
  - t: 1
    value: 0
colorCurve:
  - t: 0
    color: "#ffd166ff"
  - t: 1
    color: "#ef476f00"
seed: 42
frameNames:
  - spark_0
  - spark_1
subEmitters:
  - trigger: death
    burstCount: 6
    config:
      space: world
      shape:
        kind: ring
        radius: 8
      lifetimeMin: 100ms
      lifetimeMax: 200ms
```

```go
cfg, err := particles.LoadConfigFS(assets, "fx/fire.yaml")
if err != nil {
	return err
}
fire := &particles.Emitter{Atlas: fxAtlas}
fire.ReloadConfig(cfg) // frameNames 按 fire.Atlas 解析
```

- `LoadConfigFile`、`LoadConfigFS` 和 `UnmarshalConfigYAML` 读取定义；`SaveConfigFile` 和 `MarshalConfigYAML` 写出定义。
- 保存是确定性的：键的顺序固定，缩进为两个空格；已经是这种形式的定义，读入后再保存会逐字节一致。
- 读取时拒绝 `version` 不等于 `FormatVersion` 或出现在子发射器的 `config` 中、超过 4 层的子发射器递归、未知的键、重复的键、没有值的键、第二个 YAML 文档、整数字段带小数（例如 `maxParticles: 12.7`）、负的 `maxParticles`/`rate`/`lifetimeMin`/`lifetimeMax`/`bursts[].count`/`bursts[].countMax`/`subEmitters[].burstCount`/`trail.maxPoints`、超过包上限的值（2D/CPU `maxParticles`、爆发计数与子发射器计数上限为 `MaxParticlesLimit` = 100,000；`rate` 上限为 `MaxRateLimit` = 100,000；`trail.maxPoints` 上限为 `MaxTrailPointsLimit` = 512），以及不适用于该形状类型的尺寸（例如 `circle` 上的 `width`）。`maxParticles` 为 `0` 仍表示默认的 256，省略 `rate` 仍表示关闭持续发射；运行时存储会按需几何扩容至 `maxParticles`。
- 时长写成 Go `time.Duration` 形式的字符串，例如 `500ms` 或 `1m30s`；不带单位的数字会被拒绝，因为单位有歧义。
- 颜色写成带引号的 `"#rrggbb"`（不透明）或 `"#rrggbbaa"` 字符串。一定要加引号：不带引号的 `#` 会开始一段 YAML 注释，读取时会报告该键没有值。
- `shape.kind` 取 `point`、`circle`、`ring`、`rect`、`line`、`points` 或 `image`（`circle` 与 `ring` 支持可选的 `innerRadius` 和 `(0, 2π]` 范围内的 `arc`，`rect` 支持 `emitFrom: volume|outline`，`line` 使用 `length`，`points` 需要非空 `points` 及可选等长 `normals`，`image` 需要相对路径 `path`、可选 `[0, 1]` 范围的 `alphaThreshold` 与 `outline`，所有形状都支持局部 `offset`、`rotation` 与 `scale`）；`angleMode` 取 `fixed`（默认）或 `radial`；`space` 取 `world` 或 `local`；`blend` 取 `alpha`（默认）、`additive`、`multiply` 或 `screen`；`drawOrder` 取 `oldestFirst`（默认，最新粒子在上）或 `youngestFirst`（最早粒子在上）；`z` 在 `System.Draw`、`EffectPlayer.Draw` 以及场景中按稳定升序排列发射器（场景里每个特效槽位以 `object z + slot z` 单独排序，可与精灵穿插绘制）；`collision.mode` 取 `none`、`stop`、`bounce`、`stick` 或 `kill`，并支持 `[0, 1]` 范围的 `lifetimeLoss`、`>= 0` 的 `minKillSpeed` 与 `colliders`（`plane` 含 `point: [x, y]` 和非零 `normal: [nx, ny]`、`rect` 含 `x`/`y`/`width`/`height`、`circle` 含 `x`/`y`/`radius`，加载后解码为 `MultiCollider`）；子发射器的 `trigger` 取 `birth`、`death` 或 `collision`。`LoadConfigFile` 与 `LoadConfigFS` 会自动解析并烘焙 `kind: image` 遮罩（经 `UnmarshalConfigYAML` 读取后可调用 `Config.ResolveImageMasks(fsys)`）。
- 在子发射器的 `config` 中，`space: world` 直接在触发点的世界坐标下生成子粒子；`space: local` 将每次子爆发的局部坐标系锚定在各自的触发点上，后续触发不会拖走先前存活的子粒子，并将继承的父粒子速度旋转到该局部坐标系中。
- 子发射器只发射父发射器触发的爆发，因此其 `config` 中的 `rate` 与 `bursts` 会被忽略，2D 与 3D 一致。其 `config` 的 `seed` 为 0 时，子发射器的种子由父发射器的 `seed` 与规则所在位置派生，因此兄弟子发射器互不相同，`Reset`、`ReloadConfig` 与 `EffectPlayer.Play` 会重放相同的子粒子。
- 在 Go 代码中设置 `Collision.Collider` 会替换已加载的碰撞体（需要同时生效时可用 `MultiCollider` 组合）；`ReloadConfig` 在新配置带有 `colliders` 时安装文件碰撞体，新配置不含 `colliders` 时保留运行时设置的 `Collider` 并清除先前从文件加载的碰撞体。在场景对象（`ObjectDoc.Particles`）上配置 `collision: {tilemap: <图层名>}` 会在 `Build` 时以 `TileGridCollider` 绑定该图层的实体瓦片，该图层必须是方形瓦片的正交瓦片地图。拖尾纹理按 URI 保存（`trail.textureURI`）。
- `MarshalConfigJSON` 和 `UnmarshalConfigJSON` 以 JSON 编码同一套结构，供以 JSON 交换定义的程序使用；人编写的文件用 YAML。
- 其 JSON Schema 发布在 `https://nsgo.games/schemas/particles.v1.json`（`particles.SchemaURL`，见 [YAML 文件的 Schema](schemas.md)）。发射器文件（`*.particles.yaml` / `*.emitter.yaml`）也可以在[粒子发射器编辑器](editor.md#粒子发射器编辑器883)中带实时预览交互式编辑，并直接放置到版本 2 场景的对象上（`ObjectDoc.Particles`）。

### 热重载

`HotConfig` 保存一份定义，并把变更推送给绑定的发射器，不会重置存活粒子、PRNG、附着关系或运行时碰撞体。`ReloadBytes` 接收 `tooling/hotreload` 这类监视器交付的字节，`ReloadHook` 适合传递路径的监视器；读取失败的定义会返回错误，并保留当前定义。

```go
hot, err := particles.LoadHotConfigFile("fx/fire.yaml")
if err != nil {
	return err
}
hot.Bind(fire)
watcher.Watch("fx/fire.yaml", func(data []byte) {
	if err := hot.ReloadBytes(data); err != nil {
		log.Printf("fx/fire.yaml: %v", err)
	}
})
```

在后台 goroutine 中调用 `StageBytes`，再在游戏循环中用 `Flush` 应用暂存的定义。

## 效果文件

效果文件把作为一个效果一起播放的多个发射器组合在一起，例如爆炸的闪光、火花和烟雾，并声明游戏为它设置的类型化参数。`UnmarshalEffectYAML` 把它读成 `Effect`，`MarshalEffectYAML` 把它写回，保存方式与发射器定义一样是确定性的（参数按名称排序）：

```yaml
version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: 6
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
    offsetY: -2
    delay: 50ms
    minQuality: medium
params:
  speed:
    type: float
    float: 1.5
  tint:
    type: color
    color: "#ff8800ff"
```

- 效果级生命周期字段均可选且默认为零：`loop` 在 `duration`（默认取最长发射器窗口）结束后重启时间线，`delay` 延迟启动所有发射器，`prewarm` 在 `Play` 时按 `DefaultPrewarmStep` 固定步长确定性预热（期间不触发 `OnEvent`），`speedScale` 缩放模拟步长 `dt`（`0` 表示 `1`），`onFinished`（`none`、`disable`、`hide`、`destroy`）设置场景默认结束动作。独立的 2D 与 3D 发射器文件同样支持 `prewarm`。
- 每个发射器恰好有 `file` 与 `config` 之一：`file` 是相对资源根目录、以斜杠分隔的发射器定义路径，`config` 是按发射器文件 schema 编写、不带 `version` 的内联定义。
- `offsetX` 和 `offsetY` 让发射器偏离效果原点，`delay` 是效果开始后它多久开始，`duration` 是它发射多久（为零表示效果播放期间一直发射），`minQuality` 是它播放的最低画质等级（`low`、`medium` 或 `high`；省略表示所有等级）。`delay` 和 `duration` 是时长字符串，不能为负。
- 参数的 `type` 是 `float`、`int`、`color` 或 `vec2`，默认值写在与类型同名的键下：数字、整数、带引号的 `"#rrggbb"` 或 `"#rrggbbaa"` 颜色，或两个数字组成的列表。写在其他类型键下的值、缺少的值以及非有限值都会被拒绝。
- `Effect.SetParam(name, value)` 把已声明的参数设为 `float64` 或 `float32`、`int`、`core.Color` 或 `[2]float32`，对未声明的名称或类型不符的值返回错误，且不改动该参数。`Effect.Validate` 报告 `MarshalEffectYAML` 会拒绝的问题。

### 播放效果

`particles.NewEffectPlayer` 根据效果的内联配置和 `file` 发射器构建活动发射器，后者通过 `particles.EffectFiles`（`Particle2D` 读取发射器文件、`Particle3D` 读取 3D 发射器文件）加载。`Play(x, y)` 在某个世界位置启动，`SetTransform` 移动和旋转它（把每个 2D 和 3D 发射器的位置与偏移绕效果原点旋转，并把每个 3D 发射器的朝向绕 Z 轴旋转），`Update` 在游戏的固定步中步进它，`Draw` 把它的 2D 发射器画进 `core.Drawing`，并在每个发射器自身 `Tint` 之上再乘以 `EffectPlayer.Tint`，拖尾也一样。每个发射器在自己的 `delay` 时刻开始；在 `delay + duration` 到达时停止发射（`duration` 为零时一直发射到调用 `Stop`），停止发射后存活粒子继续老化。当所有发射窗口结束（或已调用 `Stop`）且 `TotalCount()`（合并 2D 与 3D 粒子及子发射器）与拖尾全部归零时，`Playing()` 变为 `false`、`Finished()` 变为 `true`，每次 `Play` 恰好触发一次 `OnFinished`。`StopAndClear()` / `Clear()` 在同一帧清空所有 2D、3D、子发射器与拖尾状态；`SetPaused`、`SetSpeedScale`、`Seek(t, step)` 和 `Simulate(d, step)` 可在 `EffectPlayer`、`Emitter` 和 `Emitter3D` 上控制模拟时间（二者同时提供 `Active()` 与 `IsEmitting()`）。`SetQuality(level)` 用 `quality.Level` 与每个发射器的 `minQuality` 比较；播放器默认是 `High`，因此所有发射器都会播放，直到游戏另行设置。

`Effect.SetParam`（以及用于 YAML 解码得到的数字、带引号颜色或列表的 `SetParamValue`）修改参数，播放器在下一个 `Update` 应用修改。内联配置中的任何数值或颜色字段都可以写成 `{param: name}` 或 `{param: name, scale: k}`，包括发射器的 `offsetX`、`offsetY`（3D 中还有 `offsetZ`）以及曲线、爆发、碰撞和拖尾设置里的字段：

```yaml
version: 1
emitters:
  - config:
      rate: {param: rate, scale: 0.5}
      speedMin: {param: speed}
      colorCurve:
        - t: 0
          color: {param: tint}
    offsetX: {param: offset}
params:
  rate:
    type: float
    float: 90
  speed:
    type: float
    float: 40
  tint:
    type: color
    color: "#ff8800ff"
  offset:
    type: float
    float: 6
```

绑定参数的参数类型必须与字段类型一致：数值字段（包括 3D 中的 `attractors`、`turbulence`、`colliders`、`trail` 与 `subEmitters` 数值字段，其中 `trail.lifetime` 以秒为单位）用 `float` 参数，`maxParticles` 这类整数字段用 `int` 参数，`shape.offset`、`shape.scale` 这类二维向量字段用 `vec2` 参数，颜色字段用 `color` 参数。float、int 或 vec2 绑定可以带 `scale` 乘到值上，int 结果四舍五入。绑定到未声明的参数或类型不符的字段会在加载文件时被拒绝，因此 `game check` 会报告它。绑定形状尺寸时，尺寸必须属于形状自己声明的 kind：`circle`、`ring` 用 `radius` 和 `innerRadius`，`rect` 用 `width` 和 `height`，`line` 用 `length`，`point` 不接受尺寸；其他 kind 的尺寸会被拒绝，不会悄悄改变形状。

### 粒子事件

发射器可以把粒子的死亡和碰撞报告给游戏。按发射器开启并限制每秒数量：

```yaml
emitters:
  - config:
      # ...
      collision:
        enabled: true
        mode: kill
    events:
      death: true
      collision: true
      maxPerSecond: 30
```

随后 `EffectPlayer.OnEvent(func(particles.Event))` 收到每个允许的事件，带有 `Kind`（`EventDeath` 或 `EventCollision`）、发射器在 `Emitters` 中的下标（`Emitter`）、世界位置 `X`、`Y` 和速度 `VX`、`VY`。`maxPerSecond` 按发射器在一秒窗口内计数；为零表示报告每个事件。`mode: kill` 下的碰撞会同时报告碰撞和死亡，因为两件事都发生了。

### 剔除

`EffectPlayer.SetCull(particles.EffectCull{View: cam.VisibleBounds(), Viewer: core.Point{X: cam.X, Y: cam.Y}, MaxDistance: 600})` 按相机的世界矩形、与观察点的距离或两者同时剔除效果。被剔除的播放器不步进，所以粒子和已用时间都会冻结，重新可见时从停下的位置继续；`Culled` 报告当前判定，`Draw` 也会跳过被剔除的效果。效果的包围盒覆盖它实际绘制的内容：每个 2D 粒子按尺寸、速度拉伸和旋转后的帧、每个拖尾点按拖尾宽度、每个存活的 3D 粒子按尺寸和拉伸长度，因此长条拖影或远离原点的 3D 烟柱只要有一部分在视野内，效果就继续步进。

### 3D 发射器与场景

效果文件在第二个列表 `emitters3d` 中存放 3D 发射器，键与 2D 相同：`file` 指定 3D 发射器定义，`config` 是不带 `version` 的内联 3D 发射器定义，`offsetX`、`offsetY`、`offsetZ`、`delay`、`duration` 和 `minQuality` 的行为与 2D 一致。播放器会步进它们、通过 `SetTransform3D` 同步三维变换并通过 `Emitters3D` 暴露；3D 场景对象可直接用 `particles3d: {effect: ..., params: ...}` 放置复合效果，由 `scenemodel.Renderer` 绘制各槽位的广告牌、网格与拖尾通道；`cuefx` 也通过 `EffectPlayer` 播放效果文件并遵循 `delay`、`duration`、`minQuality` 与逐线索 `params`。3D 发射器不报告粒子事件。

场景对象可以播放整个效果，并按对象设置参数：

```yaml
- id: blast
  x: 120
  y: 80
  particles:
    effect: fx/explosion.effect.yaml
    atlas: fx
    params:
      tint: "#ff8800ff"
      rate: 120
```

`sceneformat.Build` 和 `BuiltScene.Instantiate` 为该对象构建 `EffectPlayer`，按名称顺序应用参数，在对象的世界位置启动它（若设为 `autostart: false` 则保持空闲直到 `start` / `particles.start` 处理器或 `BuiltScene.StartParticles` 运行），`BuiltScene.Update` 步进它，`BuiltScene.Draw` 按 Z 顺序绘制它，并像发射器文件一样乘上对象的调制色和透明度以及图层的色调和不透明度。2D 发射器文件的 `x`、`y` 和 `rotation` 是对象坐标系中的偏移，无论对象直接引用该文件还是通过效果引用，它都落在同一位置。粒子对象内置 `start`、`stop`、`restart` 处理器与 `finished`（`particles.finished`）信号；`particles` 与 `particles3d` 上的 `onFinished`（`none`、`disable`、`hide`、`destroy`）可在结束后自动回收对象。`on_screen` 组件的 `particles` 暂停项会暂停整个效果。`BuiltScene.SetParticleQuality(level)` 把游戏的画质等级传给每个已构建的播放器（包括之后实例化的），`BuiltObject.Sync` 让效果跟随移动对象的变换。`game check` 会报告无法解析的效果文件、缺失的以文件引用的发射器、场景设置而效果未声明的参数，以及缺少帧的图集。

## 性能

`Emitter.Draw` 将所有存活且可见的粒子写入可复用的 `[]core.CanvasVertex` 缓冲，每个发射器仅提交一次 `Drawing.DrawVertices` 调用（当 `Blend != core.CompositeSourceOver` 时由 `Save`/`SetComposite`/`Restore` 包裹）。逐粒子 `ColorCurve` 着色、透明度、旋转、非均匀 `VelocityStretch` 拉伸、翻页图集帧与混合模式均留在这一批绘制中，稳态每帧零堆分配。

`examples/fountain` 是对应的压力测试场景：四个按种子生成的喷泉在每个固定步之后补足到 5000 个存活粒子，全部带旋转和淡出。用 NSGo 的性能监视器运行它，并在窗口可见时读取右上角的 FPS 一行（窗口被遮挡时 `gameloop.Loop` 会暂停）：

```sh
cd examples/fountain
go tool nsgo dev -fps
```

上下方向键以 1000 为步长调整粒子数（1000 到 20000），用来找出机器跌破显示刷新率的位置；`R` 按种子重新开始场景。

三个基准测试跟踪一帧中的 CPU 开销：

```sh
# 单次 DrawVertices 绘制 10,000 个着色、加法混合、速度拉伸粒子（0 allocs/op）
go tool nsgo test ./pkg/particles -- -run '^$' -bench Emitter10kTintedAdditiveStretchedDraw
# 单次 DrawVertices 执行 5000 个着色粒子的 Update 与 Draw（0 allocs/op）
go tool nsgo test ./pkg/particles -- -run '^$' -bench Emitter5000UpdateDraw
# 喷泉场景 5000 个粒子的单步更新与绘制（每个发射器一次 DrawVertices）
cd examples/fountain && go tool nsgo test -run '^$' -bench Scene5000 .
```

`Emitter10kTintedAdditiveStretchedDraw` 与 `Emitter5000UpdateDraw` 在稳态下均为 `0 B/op`、`0 allocs/op`（在 Apple Silicon 上步进与构建顶点缓冲约 1.0–1.2 ms/帧）。这仅度量推进粒子和录制 `DrawVertices` 的 CPU 开销，GPU 光栅化与呈现取决于目标设备（[nsgo-dev/nsgo-game#85](https://github.com/nsgo-dev/nsgo-game/issues/85)）。

## 3D GPU 友好粒子

`Emitter3D` 与 2D 发射器共享同一套核心模型（`Rate`、`RateCurve`/`RateCurveDuration`、`MaxParticles`、`Overflow`、`LifetimeMin`/`Max`、`SpeedMin`/`Max`、`SizeCurve`/`SizeCurveMax`、`AlphaCurve`/`AlphaCurveMax`、`RotationCurve`/`RotationCurveMax`、`ColorCurve`、`StartColor`、`SimulationSpace`、`Seed`、`Burst`、`Emit`、定时 `Bursts`（YAML 键 `bursts`，两种模拟器都由 `Step` 触发）、`Clear`、`Reset`），并扩展了 3D 发射形状、用于非方形公告板与非均匀网格粒子的分轴 `SizeScaleMin`/`SizeScaleMax`、3D 重力（世界空间，`SpaceLocal` 也一样）、线性阻力、散射角、多种公告板朝向模式、从远到近深度排序，以及面向 `gpu.View` 的紧凑实例化 GPU 上传管线。

```go
sparks := particles.NewEmitter3D(particles.Emitter3DConfig{
	Position:     math3d.Vec3{Y: 1},
	Direction:    math3d.Vec3Up(),
	Shape:        particles.Cone(0.3, 0.4),
	Billboard:    particles.BillboardStretched,
	Blend:        particles.BlendAdditive,
	Rate:         4000,
	MaxParticles: 10000,
	LifetimeMin:  600 * time.Millisecond,
	LifetimeMax:  1400 * time.Millisecond,
	SpeedMin:     3,
	SpeedMax:     9,
	Spread:       0.2,
	Drag:         0.5,
	Gravity:      math3d.Vec3{Y: -9.8},
	SizeMin:      0.05,
	SizeMax:      0.15,
	ColorCurve: particles.ColorCurve{
		{T: 0, Color: core.RGBA(0xffd166, 1)},
		{T: 1, Color: core.RGBA(0xef476f, 0)},
	},
	Seed: 280,
})
```

### 3D 发射形状

`Emitter3D.Shape`（`Shape3D`）相对于 `Position` 生成粒子。内置形状使用发射器的 `(side, Direction, forward)` 坐标系；点集与网格表面保留自身的坐标和法线，改变 `Direction` 不会移动它们：

| 形状 | 分布方式 |
| --- | --- |
| `Point3D()` | 精确出生在 `Position`（`Shape3D` 的零值）。 |
| `Sphere(radius)` | 在半径为 `radius` 的球体内部均匀分布；支持 `.Shell()`、`.Thickness(f)`（`f` 在 `[0, 1]`，0 为球壳、1 为满体积）与 `(0, 2π]` 的 `.Arc(radians)`。 |
| `Hemisphere(radius)` | 在沿 `Direction` 方向的上半球内部均匀分布；支持 `.Shell()`、`.Thickness(f)` 与 `.Arc(radians)`。 |
| `Box(width, height, depth)` | 在以 `Position` 为中心的 `width × height × depth` 长方体内均匀分布；调用 `.EmitSurface()`（`emitFrom: surface`）按面积在六个面采样，或调用 `.Edges()`（`emitFrom: edges`）按边长在十二条棱采样。 |
| `Cone(radius, angle)` | 支持底盘（`Base`，默认）、圆台体积（`Volume()`）与侧面（`EmitSurface()`），并可配置 `.Length(l)` 与 `(0, 2π]` 的 `.Arc(radians)`。 |
| `Ring3D(radius)` | 在垂直于 `Direction`、半径为 `radius` 的圆周上均匀分布；支持 `.Arc(radians)`。 |
| `RingThick3D(radius, inner)` | 在 `inner` 与 `radius` 之间的圆环面上均匀分布（YAML 键 `innerRadius`）；`inner` 为 0 时铺满圆盘；支持 `.Arc(radians)`。 |
| `Points3D(points)` / `PointsWithNormals3D(points, normals)` | 从显式局部点集（及可选发射法线）中均匀选取出生位置。 |
| `PointCloud3D(pc)` / `PointCacheShape3D(path, pc)` | 从 `PointCache` 的位置中均匀选取；每个点的法线决定发射方向，颜色像 `StartColor` 采样一样在粒子整个生命周期内乘到粒子的颜色和透明度上（`EmitParams3D.Color` 覆盖时以覆盖色为准），`GPUEmitter3D` 同样支持，UV 通过 `Particle3D.PointUV` 报告。`ParsePointCache` 读取 Unity VFX Graph 的 `.pcache` 文件（ascii 与二进制）。 |
| `MeshSurface(surf)` / `MeshShape3D(path, surf)` / `EmitFromTriangles(pos, idx)` / `render3d.EmitFromMesh(mesh)` | 按三角形面积加权在网格表面均匀采样并沿外法线发射，`NewMeshSurface3DWithNormals` 构建的表面则沿插值后的顶点法线发射；空网格或退化网格安全回退到原点。 |

所有 `Shape3D` 均支持局部 `Offset`、`Rotation`（四元数）与 `Scale`（零值表示 `(1, 1, 1)`），在 `Emitter3D.Rotation` 与 `Position` 之前仅作用于出生位置和形状方向，不改变 `Emitter3D.Direction`。将 `DirectionMode` 设为 `DirectionModeShapeNormal`（`directionMode: shapeNormal`）可沿形状外法线/径向发射，`Spherize`（`[0, 1]`）向球心外径向混合（`0` 与既有输出逐比特一致），`RandomizeDirection`（`[0, 1]`）向均匀随机 3D 方向混合。所有 3D 形状模式、变换、扇区角与方向模式同样适用于 `GPUEmitter3D`。

可通过 `Kind()`（`Shape3DKind`，如 `Shape3DCone`，其 `String()` 即序列化的 `kind`）、`Radius()`、`InnerRadius()`（同时报告是否由 `RingThick3D` 设置）、`Angle()`、`Width()`、`Height()`、`Depth()`、`ConeLength()`、`ArcAngle()`、`ThicknessValue()`、`Points()`、`PointNormals()`、`PointColors()`、`PointUVs()`、`PointCachePath()`、`MeshPath()` 与 `Surface()` 读取 `Shape3D` 的参数。

### 3D 力场、速度曲线、吸引子与湍流

- **重力倍率与速度曲线**：`GravityScale`（及可选 `GravityScaleCurve`）将项目 `physics.gravity3D`（或 `Emitter3D.SetWorldGravity`）按倍率叠加到 `Gravity`；`VelocityOverLifetime`（`world` 或 `local` 空间的 `x`/`y`/`z` 曲线）叠加分轴速度偏移，`SpeedModifier` 缩放移动速率，`LimitVelocity`（`speed`、`dampen` ∈ `[0, 1]`）限制速率，`DragQuadratic`（`dv/dt = -k v²`，可选 `DragMultipliedBySize`）施加二次阻力。`OrbitVelocity` 使用 Rodrigues 旋转绕 `Direction` 轴公转，`RadialAccel` 沿发射器原点径向加速，`TangentialAccel` 沿径向与 `Direction` 的垂直切线加速，`Damping` 线性降低速度并在零处停止而不反向。
- **吸引子（`Attractors []Attractor3D`）**：支持 `SphereAttractor3D`、`BoxAttractor3D` 与 `VectorFieldAttractor3D`（网格 `VectorField3D` 或运行时回调 `VectorFieldFn`；存活粒子很多时 `Step` 可能在多个 goroutine 上同时调用它，因此它必须能安全地并发调用），可配置 `Strength`（正吸引、负排斥）、距离衰减指数 `Attenuation` 以及朝向 `Direction`（默认 `-Z`）混合的 `Directionality`。旋转后的矢量场无论是否设置 `Size`，都在自身坐标系中（绕 `Position`）采样。`Tightness`（0 到 1）让矢量场直接设定速度而不是施加加速度：每 1/60 秒把粒子速度与场速度（采样值 × `Strength`）之差缩小这一比例，`1` 让粒子紧贴场运动，场外的粒子保持原速度。
- **湍流（`Turbulence Turbulence3D`）**：基于确定性种子的五次值噪声无散度 3D 旋度场（`Strength`、`Scale`、`Speed`、`Seed`），可选分形倍频 `Octaves`（`1..8`）、`OctaveScale`（默认 `2`）、`OctaveMultiplier`（默认 `0.5`）及定向滚动 `Scroll`（`x`、`y`、`z`，设置后取代固定相位漂移方向）。

### 3D 碰撞与子发射器

- **碰撞（`Colliders []Collider3D`、`CollisionRadius`）**：支持对 `PlaneCollider3D`、`BoxCollider3D`（轴对齐或旋转）、`SphereCollider3D`、`SDFCollider3D` / `SDFGridCollider3D`、`HeightFieldCollider3D`（`*world3d.Heightmap` 和可序列化 `*HeightGrid3D` 均直接满足 `HeightField3D` 接口）以及 `RaycastCollider3D`（用于接入 `physics3d` 射线检测）的扫掠碰撞，支持 `Bounce`、`Friction` 与 `Kill`。SDF 碰撞体的 `Position`、`Rotation` 与统一缩放 `Scale` 决定其网格或函数在世界中的位置，在物体空间烘焙的 SDF 会跟随物体。
- **场文件**：`vectorField` 或 `sdf` 网格可用 `file`（从项目根目录起、以斜杠分隔的路径）代替内联的 `vectors` 或 `distances`。文件没有文件头：按 X 优先顺序存放 `sizeX*sizeY*sizeZ` 个采样（矢量为 X、Y、Z），小端 `float32`，设 `encoding: float16` 时为 `float16`。`LoadConfig3DFS`、`LoadConfig3DFile`、场景、过场动画、特效和 cue 会加载它，资源检查会报告缺失或格式错误的文件；自行解码 YAML 的代码调用 `LoadFieldFiles3D`。`VectorField3D.MarshalBinary` 与 `SDFGrid3D.MarshalBinary` 用于写出该文件。
- **子发射器（`SubEmitters []SubEmitterRule3D`）**：支持 `SubEmitterAtStart`（`atStart`）、`SubEmitterAtEnd`（`atEnd`）、`SubEmitterAtCollision`（`atCollision`）与存活期间按 `Frequency` Hz 持续发射的 `SubEmitterConstant`（`constant`），可配置 `Amount` 与 `InheritVelocity`。递归深度上限为 4 层，整棵发射器树的总存活粒子数受 `MaxTotalParticles`（或安全默认预算）约束。`SpaceLocal` 子发射器会将每次触发生成的子粒子锚定在各自触发点。`TotalCount()` 返回自身及全部递归子粒子数，`AppendInstances` / `AppendFlipbookInstances` / `AppendMeshInstances` / `AppendTrailVertices` 会自动包含子发射器，写进同一个缓冲区，按父发射器的混合模式与布局一次绘制。子发射器有自己的 `Blend` 与 `Flipbook`，所以要用 `SortOwnByDepth` 与 `AppendOwnInstances` / `AppendOwnFlipbookInstances` 逐个绘制层级中的每个发射器；`scenemodel` 渲染器对场景发射器和 `SetParticles3D` 发射器就是这样做的。
- **运行时回调**：重新载入的同一下标条目种类相同且没有自己的回调时，`ReloadConfig` 会保留碰撞体的 `SDFFunc`、`HeightField` 与 `Raycast`、吸引子的 `VectorFieldFn` 以及网格形状的表面，因此通过 `EffectPlayer.Emitters3D()` 装上的回调在 `Play` 和参数变化后仍然有效。

### 3D 丝带/管状拖尾、翻页图集与网格粒子

- **3D 拖尾（`Trail *Trail3DConfig`、`AttachTrail3D`、`DetachTrail3D`）**：逐粒子有界点数的 `Trail3DRibbon`（面向相机的丝带）或 `Trail3DTube`（使用平行输运标架、截面边数为 `RadialSegments` 的管状网格）。粒子死亡、`DetachTrail3D` 以及不带拖尾的 `ReloadConfig` 会把活动拖尾移入淡出队列，每条拖尾保留原有的样式与 `Lifetime`，直至所有顶点过期回收。通过 `AppendTrailVertices` 打包为 36 字节 `Trail3DVertexStride`（与 `render3d.TrailVertexStride` 逐字节兼容），并用 `NewTrail3DPipeline` 与 `GPUParticleTrails3D` 单次绘制。
- **翻页图集动画（`Flipbook Flipbook3D`）**：通过 `Columns`（水平帧数）、`Rows`（垂直帧数）、`FPS`（为 0 时在粒子生命周期内线性播完所有帧）、`Offset`、`Loop` 与确定性 `RandomStart` 驱动逐实例 UV 子矩形。在 `ParticlePipelineOptions` 与 `GPUParticles3DOptions` 上启用 `Flipbook: true`（56 字节 `ParticleFlipbookInstanceStride` 与 `ParticleFlipbookTexturedWGSL`）。
- **网格粒子**：将每个粒子作为带独立 3D 朝向（`AngularVelocityMin`/`Max` 或 `AlignToVelocity`）的实例化网格绘制。`AppendMeshInstances` 输出 84 字节 `ParticleMeshInstanceStride`（与 `render3d.InstanceStride` 逐字节一致），既可使用 `particles.NewGPUMeshParticles3D` + `particles.NewMeshParticlePipeline`，也可直接通过 `render3d.UploadParticleInstances(instBuf, emitter)` + `gpuMesh.DrawInstanced(pass, instBuf)` 接入 `render3d` 实例化管线。

### 公告板模式、HDR 颜色、混合、深度写入与排序

- **`BillboardSpherical`**（默认）：与相机视平面平行的全向公告板，支持逐粒子滚转（`InitialRotationMin`/`Max`、`RotationSpeedMin`/`Max`、`RotationCurve`）。
- **`BillboardCylindrical`**：锁定到 `Emitter3D.Axis`（默认 `+Y`）轴的圆柱公告板，仅绕该轴转向相机。
- **`BillboardStretched`**：沿粒子速度方向对齐并按速率拉伸的公告板（长度 `size + speed * StretchFactor`，`StretchFactor` 默认 `0.05` 秒），可通过 `StretchMin` / `StretchMax`（`stretchMin` / `stretchMax`）按尺寸倍数夹紧拉伸长度。
- **`BillboardHorizontal`**（`billboard: horizontal`）：位于垂直于 `Axis`（默认 `+Y`，即世界 XZ 平面）的世界平面内，无论相机角度如何都保持该法线并支持逐粒子滚转。
- **`BillboardFixed`**（`billboard: fixed`）：朝向配置的 `Axis` 法线（默认 `+Z`，在 `SpaceLocal` 中随 `Emitter3D.Rotation` 旋转）并支持逐粒子滚转。
- **`BillboardVelocity`**（`billboard: velocity`）：沿速度方向对齐并面向相机，但不拉伸长度。
- **HDR / 自发光颜色**：`Emitter3D.Intensity`（`intensity:`，默认 `1`）与按归一化年龄采样的 `IntensityCurve`（`intensityCurve:`），以及 `Trail3DConfig` 上的同名字段，在着色器中缩放 RGB 以保持打包颜色仍为 8 位；大于 `1` 的值在 HDR / `LinearOutput` 通道中不截断（可驱动场景泛光），在 LDR 目标上自动截断。
- **混合模式、Alpha 裁剪与深度写入**：支持 `BlendAlpha`（`alpha`，默认）、`BlendAdditive`（`additive`）、`BlendPremultiplied`（`premultiplied`）、`BlendMultiply`（`multiply`，`gpu.BlendMultiply()`）与 `BlendOpaque`（`opaque`，`gpu.BlendOpaque()`）。各模式的 `Color`、`ColorCurve` 与 `AlphaCurve` 都是直通 alpha，`BlendPremultiplied` 由粒子、网格与拖尾着色器把 RGB 乘以 alpha。`AlphaCutoff`（`alphaCutoff:`，范围 `(0, 1]`，`0` 表示关闭）会丢弃低于阈值的片元。`DepthWrite`（`depthWrite:`）对 `opaque` 与开启 Alpha 裁剪的发射器默认为 `true`，其余默认为 `false`；不透明与 Alpha 裁剪发射器在 `scenemodel` 的不透明阶段而非透明阶段绘制。
- **排序模式与优先级**：`Sort`（`sort: depth | oldestFirst | youngestFirst | none`，透明/预乘/正片叠底默认 `depth`，加法/不透明默认 `none`）由 `e.SortParticles(camPos, camForward)` 执行（`oldestFirst` / `youngestFirst` 在交换移除后仍稳定保持生成顺序）。`SortPriority`（`sortPriority:`）在 `scenemodel` 中优先于原点深度调整发射器绘制顺序（值越大越晚绘制、显示在上层）。

### 实例化 GPU 绘制（`GPUParticles3D`）

`GPUParticles3D` 持有共享的 4 顶点单位四边形缓冲（`StepVertex`）以及可自动扩容的 40 字节逐实例缓冲（`StepInstance`：`center: vec3<f32>`、`right: vec3<f32>`、`up: vec3<f32>`、`color: unorm8x4`），只需单次 `DrawIndexedInstanced` 调用即可绘制上万个粒子。它不依赖计算着色器或存储缓冲，因此可在 WebGL 2 / OpenGL ES 3.0、Metal、Vulkan、D3D11 与 WebGPU 上一致运行。

`ParticleWGSL`、`ParticleSoftCircleWGSL` 与 `ParticleTexturedWGSL` 均在 `@group(0) @binding(0)` 绑定标准 3D 相机 uniform（`view`、`proj`、`view_proj`、`eye`），与 `render3d.CameraBuffer` 逐字节兼容。它们把实例颜色视为 sRGB、把纹理采样视为线性值（颜色纹理请用 sRGB 格式上传），在线性空间着色，并在输出时编码为 sRGB；为线性 HDR 目标设置 `ParticlePipelineOptions.LinearOutput`，或 `ColorFormat` 为 sRGB 格式时则直接写出线性值：

```go
// 在 gpu.View 的 OnReady 中：
pipe, err := particles.NewParticlePipeline(cx, dev, particles.ParticlePipelineOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
	Blend:        sparks.Blend,
	SoftCircle:   true,
})
gpuParticles, err := particles.NewGPUParticles3D(cx, dev, particles.GPUParticles3DOptions{
	Capacity: sparks.MaxParticles,
})

// 在固定步 Update 中：
sparks.Step(dt)

// 在 gpu.View 的 OnFrame 中：
if sparks.Blend != particles.BlendAdditive {
	sparks.SortByDepth(cam.Pos, cam.Forward())
}
_ = gpuParticles.Upload(sparks, cam.Right(), cam.Up())
pass.SetPipeline(pipe)
pass.SetBindGroup(0, camBuf.BindGroup())
gpuParticles.Draw(pass) // 单次 DrawIndexedInstanced 绘制全部存活粒子
```

### 用 YAML 编写 3D 发射器定义

`Emitter3DConfig` 遵循与 2D `Config` 相同的版本化 YAML（及 JSON）约定，提供 `LoadConfig3DFile`、`LoadConfig3DFS`、`UnmarshalConfig3DYAML`、`SaveConfig3DFile`、`MarshalConfig3DYAML`、`UnmarshalConfig3DJSON` 与 `MarshalConfig3DJSON`。保存时按固定键序确定性输出；读取时拒绝未知字段、错误或缺失的 `version`、嵌套子发射器中的 `version` 键、超过 4 层的子发射器递归、空值、非有限浮点数、负的计数/发射率/寿命/半径/帧率、超过导出上限的计数或发射率（CPU `maxParticles`、`fallbackMaxParticles`、`maxTotalParticles` 与子发射器 `amount` 上限为 `MaxParticlesLimit` = 100,000；`simulation: gpu` 的 `maxParticles` 上限为 `MaxGPUParticlesLimit` = 1,000,000；`rate` 与子发射器 `frequency` 上限为 `MaxRateLimit` = 100,000；`trail.maxPoints` 上限为 `MaxTrailPointsLimit` = 512）、与 `shape.kind` 不匹配的形状参数，以及与 `kind` 不匹配的碰撞体/吸引子数据（`sdf`、`heightGrid`、`vectorField`）。每个 3D 碰撞体支持 `mode`（默认 `bounce`，可选 `stop`、`stick` 或 `kill`；旧的 `kill: true` 仍兼容）、`[0, 1]` 范围的 `lifetimeLoss` 与 `>= 0` 的 `minKillSpeed`。`Emitter3D` 切片与 `scenemodel` GPU 实例缓冲均按需几何扩容，不会在初始时直接按 `maxParticles` 全量分配。其 JSON Schema 发布在 `https://nsgo.games/schemas/particles3d.v1.json`（`particles.Schema3DURL`，见 [YAML 文件的 Schema](schemas.md)）。

`points` 形状要么列出 `points` 及可选的 `normals`、`colors`（带引号的十六进制）和 `uvs`（`{u, v}`），每项长度都与 `points` 相同；要么用 `pointCache` 指向一个 `.pcache` 文件（相对资源根目录、以斜杠分隔的路径），保存时仍写回这个引用。`LoadConfig3DFS` 从同一文件系统加载该缓存，`LoadConfig3DFile` 从工作目录加载；用 `UnmarshalConfig3DYAML` 解码后，需以资源读取函数调用 `ResolvePointCaches3D`，`scenemodel`、`sceneformat`、过场动画时间轴和 `EffectPlayer`（经由 `EffectFiles.ReadFile`）都会这样做。缓存缺失或无法解析时，加载和 `game check` 都会失败，并指向 `shape.pointCache` 所在行。

`mesh` 形状保存为它的 `meshPath`，因此要用 `MeshShape3D(path, surf)` 构建；没有路径的网格形状无法保存。读取时需要网格表面：向 `UnmarshalConfig3DYAMLWith`、`UnmarshalConfig3DJSONWith`、`LoadConfig3DFileWith` 或 `LoadConfig3DFSWith` 传入 `Config3DOptions.ResolveMeshSurface`，效果内联的 3D 配置则向 `NewEffectPlayer` 传入 `EffectFiles.MeshSurface3D`。`scenemodel.Assets.ParticleMeshSurface` 从 `meshPath` 指向的模型读取表面，场景构建、过场动画时间轴和 `game check` 都这样做。没有解析器，或模型缺失、没有三角形时，读取失败，错误信息会给出该路径。

### 在过场动画时间轴中使用 3D 发射器

3D 时间轴过场动画的 `control` 轨道可通过 `particles3d:` 引用版本 1 的 3D 发射器定义（可配合 `target` 与局部空间 `offset: [x, y, z]`，见 [过场动画](cutscene.md)）。由于时间轴拖动（`Seek`）需要精确且与访问顺序无关的回放，无论定义中是否写了 `simulation:`，`cutscene.TimelinePlayer` 始终构建 CPU 版 `particles.Emitter3D` 并以 60 Hz 固定步长模拟，同时将种子 `0` 提升为 `1`。将 `tl.ActiveParticleEmitters3D()` 传给 `scenemodel.Renderer.SetParticles3D(...)`，`PrepareScene`、`RecordScene`、`CaptureFrame` 与 `Draw` 就会在透明几何之后开启深度测试（不写深度、沿用发射器的混合模式）绘制它们，并将数量计入 `RenderStats`。外部发射器会与场景内置发射器一起按相机深度由远到近稳定排序，等深度时保留提交顺序。在 `PrepareScene` 之后设置的发射器由下一次绘制调用上传；上传失败时，失败的那个发射器及列表中排在它之后的发射器不会被绘制（排在它之前的仍会绘制），`CaptureFrame` 直接返回该错误，否则由下一次 `Prepare` 或 `PrepareScene` 返回。

### 3D 一万粒子性能基准

`Emitter3D` 采用紧凑的数组结构体（SoA）存储、交换删除（swap-remove）过期回收与可复用基数排序缓冲：

```sh
go tool nsgo test ./pkg/particles -- -run '^$' -bench BenchmarkEmitter3D10k
```

在 Apple Silicon 上对 10,000 个活跃粒子测得（全部基准均为 `0 B/op`、`0 allocs/op`）：

- `BenchmarkEmitter3D10kStepAndPack`：约 `0.45 ms/帧`（加法混合 / 无需排序路径）。
- `BenchmarkEmitter3D10kStepSortAndPack`：约 `0.58 ms/帧`（透明混合 + 从远到近基数排序路径）。
- `BenchmarkEmitter3D10kWithCollision`：约 `0.43 ms/帧`（平面弹性与摩擦碰撞）。
- `BenchmarkEmitter3D10kWithAttractors`：约 `0.29 ms/帧`（带衰减球形吸引子）。
- `BenchmarkEmitter3D10kWithTurbulence`：约 `0.48 ms/帧`（确定性 3D 旋度噪声湍流）。
- `BenchmarkEmitter3D10kWithVelocityCurves`：约 `2.02 ms/帧`（公转、径向、切向与阻尼曲线）。
- `BenchmarkEmitter3D10kWithFlipbookAndMesh`：约 `1.73 ms/帧`（翻页图集帧 + 84 字节网格实例矩阵）。

全部 10,000 粒子特性路径均稳态零分配并远低于 16.6 ms（60 fps）桌面帧预算。

### 大型 3D 特效的 GPU 模拟

写有 `simulation: gpu` 的 3D 定义在计算着色器中步进并打包粒子，因此数十万粒子的特效在引擎 goroutine 上几乎只剩发射新粒子的开销。在没有计算着色器的设备上（WebGL 2、OpenGL ES 3.0），以及始终在 CPU 上模拟的场景、特效与过场动画时间轴中，同一文件改在 CPU 上运行，设置了 `fallbackMaxParticles` 时以它代替 `maxParticles`，且最多 `MaxParticlesLimit` 个粒子（即 `CPUConfig3D` 返回的配置）：

```yaml
version: 1
simulation: gpu
maxParticles: 200000
fallbackMaxParticles: 8000
rate: 100000
lifetimeMin: 1.5s
lifetimeMax: 2.5s
shape:
  kind: box
  width: 40
  height: 1
  depth: 40
gravity:
  y: -9.8
blend: additive
```

`NewSimulatedEmitter3D` 根据定义与设备选择模拟器，游戏只改数据即可切换：

```go
// 在 gpu.View 的 OnReady 中：
rain, err := particles.NewSimulatedEmitter3D(cx, dev, cfg, particles.SimulatedEmitter3DOptions{})

// 在固定步 Update 中：
rain.Step(dt)

// 在 gpu.View 的 OnFrame 中、绘制它的渲染通道之前：
var cp *gpu.ComputePass
if rain.OnGPU() {
	cp = frame.BeginComputePass()
}
_ = rain.Prepare(cp, cam.Pos, cam.Forward(), cam.Right(), cam.Up())
if cp != nil {
	cp.End()
}
pass.SetPipeline(pipe) // 来自上文的 NewParticlePipeline
pass.SetBindGroup(0, camBuf.BindGroup())
rain.Draw(pass)
```

`Step`、`Advance`、`Burst`、`Emit`、`Count`、`Active`、`Clear` 与 `Reset` 在两种模拟器上的行为都与 `Emitter3D` 相同；在 CPU 上，`Count` 与 `Active` 包含子发射器的粒子。在 CPU 上，`Draw` 记录一次实例化四边形绘制：带 `flipbook` 的定义绘制序列帧实例，此时 `Flipbook()` 返回 true，管线需要设置 `ParticlePipelineOptions.Flipbook`；`trail` 以及 `mesh`、`trail` 类型的 `drawPasses` 会被拒绝并指出该字段。GPU 路径 `GPUEmitter3D`：

- 在 CPU 上用与 `Emitter3D` 相同的带种子 PCG 序列发射，粒子的出生位置、速度、寿命、尺寸、分轴 `SizeScale`、`StartColor`、曲线插值因子与旋转都与 CPU 路径一致，且只上传新粒子；GPU 负责每个槽位的老化、积分、过期与打包，CPU 从不回读粒子数据。
- 支持 3D 定义中发射（`RateCurve`、`OverflowKillOldest`、`Emit`）、运动、大小、分轴缩放、颜色、`StartColor`、透明度与旋转的字段及其上下限曲线与逐控制点缓动，以及 `space: local`、所有公告板模式与 `ReduceFlashes`。
- 不提供逐粒子读取（`Particle`、`Particles`）：`CPU()` 返回 nil。
- 透明混合与预乘混合的特效在计算着色器中由远到近排序：`Prepare` 以 `camPos` 为起点、沿 `camForward` 做双调排序，与 CPU 路径的 `SortByDepth` 一致；加法混合的特效跳过排序，改用计算着色器前缀和按槽位顺序压缩存活粒子。排序把 `maxParticles` 补齐到 2 的幂 n，每帧执行 log2(n)·(log2(n)+1)/2 次调度（20 万粒子时为 171 次），而加法混合压缩只需 ceil(log2(`maxParticles`)) 次调度（20 万粒子时为 18 次），因此最大的特效宜用顺序无关的 `blend: additive`。
- 在 GPU 上把存活实例压缩到实例缓冲头部并写入 20 字节的 `DrawIndexedIndirect` 参数缓冲，随后用单次 `DrawIndexedIndirect` 调用只绘制存活粒子，CPU 无需回读。
- 每次 `Step` 都排入队列，直到 `Prepare` 把它录制下来，因此发射器步进的每一帧都要调用 `Prepare`，即使它在屏幕外、跳过了 `Draw`。
- 仅用于视觉：不同厂商的 GPU 结果末几位不同，不要把它纳入回放状态校验。过场动画时间轴中的 `particles3d:` 片段无论是否设置了 `simulation: gpu`，都始终在 CPU 版 `Emitter3D` 上模拟，以保证 `Seek` 的确定性回放。
- 以下情况会被拒绝并指出该字段（`ValidateGPUConfig3D`），而不是回退：设备容纳不下（或对需排序的特效而言排不下）的 `maxParticles`，以及只有 CPU 模拟器支持的字段 `maxTotalParticles`、`gravityScale`、`gravityScaleCurve`、`velocityOverLifetime`、`speedModifier`、`limitVelocity`、`dragQuadratic`、`dragMultipliedBySize`、`orbitVelocity`、`radialAccel`、`tangentialAccel`、`damping`、`angularVelocityMin`、`angularVelocityMax`、`alignToVelocity`、`flipbook`、`colliders`、`attractors`、`turbulence`、`trail`、`subEmitters` 与 `drawPasses`；用到这些字段的效果请设 `simulation: cpu`。加载与保存（`UnmarshalConfig3DYAML`、`MarshalConfig3DYAML`）以及任何设备上的 `NewSimulatedEmitter3D` 同样拒绝 `gpu` 定义中的这些字段，因此文件能否加载与设备无关。

```sh
go tool nsgo test ./pkg/particles -- -run '^$' -bench 200k
```

`render3d.ParticleStats(emitters...)` 报告这些发射器为一帧增加的统计，可通过 `RenderStats.Add` 与渲染计划的统计合并：存活粒子数记入 `Particles`，其中在计算着色器中模拟的也记入 `GPUParticles`；每个有绘制的发射器记一次透明绘制，每个绘制的存活实例记两个三角形和四个顶点（GPU 路径经 `DrawIndexedIndirect`，CPU 路径经 `DrawIndexedInstanced`）。`RenderStats.Summary` 以 `particles=N (gpu=M)` 输出它们，MCP 桥的 `game_perf_readout` 以 `particles` 与 `gpu_particles` 输出。

对上面的 20 万粒子特效，在 Ryzen 9 3900X 上 CPU 步进与打包（`BenchmarkEmitter3D200kStepAndPack`）每帧约 35 ms，而 GPU 路径中 CPU 承担的部分（`BenchmarkGPUEmitter3D200kStep`）每帧约 0.8 ms，且无内存分配。

| 之前（CPU 模拟器 / 无计算着色器回退路径） | 之后（GPU 计算着色器模拟器，`simulation: gpu`） |
| --- | --- |
| ![在 CPU 路径上模拟的 3D 火星喷泉](../../screenshots/particles3d-gpu-sim/before.png) | ![同一份定义在计算着色器中模拟并按深度排序的 3D 火星喷泉](../../screenshots/particles3d-gpu-sim/after.png) |

## 阻尼、径向与切向力

2D 发射器可以像 Godot 的 `CPUParticles2D` 一样给粒子加阻尼，并绕发射器位置推动粒子。每种力都是一个范围，每个粒子在生成时按发射器的种子从中取一个值，与 `speedMin`、`speedMax` 相同；默认全部为零，发射器保持原样：

- `gravityScale`（`Emitter.GravityScale`）：将项目 `physics.gravity2D`（或 `WorldGravityX`/`WorldGravityY`）按倍率叠加到 `gravityX`/`gravityY`，并可在特效中绑定参数。
- `dampingMin`、`dampingMax`（`dampingCurve`）：每秒线性降速，`dampingCurve` 按生命周期乘以粒子生成时的阻尼值；`dragQuadratic`（`dv/dt = -k v²`）与 `dragMultipliedBySize` 提供与速度平方成正比的阻力。
- `radialAccelMin`/`Max`（`radialAccelCurve`）、`tangentialAccelMin`/`Max`（`tangentialAccelCurve`）及 `orbitVelocityMin`/`Max`（`orbitVelocityCurve`，单位为圈/秒，正值顺时针绕发射器原点公转）。
- `velocityOverLifetime`（`world` 或 `local` 空间的 `x`/`y` 曲线）、`speedCurve` 与 `limitVelocity`（`speed`、`dampen` ∈ `[0, 1]`）。

发射器位置在世界空间中是 `X`、`Y`，在局部空间（`space: local`）中是局部原点。

```yaml
dampingMin: 20
dampingMax: 40
radialAccelMin: -60
radialAccelMax: -30
tangentialAccelMin: 80
tangentialAccelMax: 120
```

## 2D 力场、旋度湍流、翻页动画、速度拉伸与混合模式

2D 发射器还支持世界空间力场、无散度旋度噪声湍流、翻页图集动画、沿速度对齐拉伸和画布混合模式；这些能力在固定 `Seed` 与 `dt` 下完全确定，支持 YAML/JSON 往返序列化，并可在 `Effect` 文件中绑定参数：

- **力场（`Attractors []Attractor2D`）**：`PointAttractor2D`（正值吸引、负值排斥，支持 `Attenuation` 衰减与可选 `Directionality`）、`VortexAttractor2D`（顺/逆时针漩涡与可选向心 `RadialStrength`）、`BoxWindAttractor2D`（沿 `DirectionX`/`DirectionY` 吹拂的定向矩形风区）以及 `VectorFieldAttractor2D`（双线性 `VectorField2D` 网格或运行时回调 `VectorFieldFn`）。
- **旋度湍流（`Turbulence Turbulence2D`）**：基于确定性种子的五次值噪声无散度 2D 旋度场（`Strength`、`Scale`、`Speed`、`Seed`），可选分形倍频 `Octaves`（`1..8`）、`OctaveScale`（默认 `2`）、`OctaveMultiplier`（默认 `0.5`）及定向滚动 `Scroll`（`x`、`y`）。
- **翻页动画（`Flipbook Flipbook2D`）**：支持按 `Columns`/`Rows` 网格切分单帧图集或按顺序播放 `Flipbook.Frames`/`Emitter.Frames`（`Enabled: true` 或 `FPS > 0`），支持按帧率或按粒子生命周期推进、`Offset`、`Loop` 与确定性 `RandomStart`。
- **速度对齐拉伸（`AlignToVelocity`、`VelocityStretch`、`StretchMin`、`StretchMax`）**：将粒子朝向对齐到速度方向 `atan2(VY, VX)`，并沿局部 X 轴按 `1 + speed * VelocityStretch` 拉伸，限制在 `[StretchMin, StretchMax]` 范围内。
- **混合模式（`Blend core.CompositeOp`）**：支持 `alpha`（`core.CompositeSourceOver`）、`additive`（`core.CompositeLighter`）、`multiply`（`core.CompositeMultiply`）与 `screen`（`core.CompositeScreen`）。

## 3D 可见性包围盒、视锥剔除、即发即忘生成与骨骼/挂点附着

- **3D 可见性包围盒与视锥剔除**：`Emitter3D.Bounds()` 返回包裹全部存活粒子（含公告板尺寸与速度拉伸）、拖尾及子发射器的保守世界空间 `math3d.AABB`，在 `Step`/`Advance`/`Emit` 同一次遍历中更新而无需二次扫描。`.particles3d.yaml` 支持可选的发射器局部固定包围盒 `bounds: {center, size}`（`Emitter3DConfig.Bounds` / `Emitter3D.FixedBounds`），`Particles3DRef.cullMargin` 在剔除前向各方向扩展包围盒。`scenemodel.Renderer` 对包围盒落在相机视锥外的场景发射器、即发即忘发射器和 `SetParticles3D` 外部发射器直接跳过深度排序、GPU 上传与绘制。设置 `Particles3DRef.offscreen: pause`（默认 `simulate`）可在离屏时暂停 `StepParticles`，保持粒子数量与 PRNG 状态不变。
- **即发即忘 3D 特效生成**：`scenemodel.Renderer.SpawnParticles3D(ref, at)` 与 `SpawnParticles3DAttached(ref, node, offset, follow)` 通过场景资源解析器加载 `.particles3d.yaml`，按定义池化发射器与 GPU 实例缓冲，在 `Renderer.StepParticles`（或 `Built.StepParticles`）中步进，并在发射结束且所有粒子、拖尾和子发射器归零后自动回收。返回的 `ParticleHandle` 提供 `Stop()`、`StopAndClear()` 与 `Alive()`。
- **骨骼/挂点附着与跟随规则**：3D 场景中 `Particles3DRef.attach` 支持 `<objectID>`、`<objectID>/<gltfNode>`、`<objectID>/#<index>` 或挂点（`<objectID>/<socket>`、`<path>@<socket>`），配合 `follow: {position: true, rotation: true, scale: false}`；启用 `follow.scale: true` 时会同步缩放发射形状与粒子尺寸，`follow.rotation: false` 则在骨骼旋转时保持发射方向与世界对齐。2D 场景中 `ParticlesRef.attach: {object, bone}` 将粒子发射器或效果附着到 `skeletal` 对象的骨骼（`Skeleton.WorldBone`）上并支持相同的 `follow` 开关。未知对象、骨骼或挂点会在校验或构建阶段返回带字段路径的 `*sceneformat.FieldError`。
