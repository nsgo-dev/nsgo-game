---
title: lights2d
description: 用点光、聚光和方向光照亮 2D 场景，支持阴影和法线贴图。
group: 2D 游戏
order: 43
---

`game/lights2d` 为 NSGo 画布提供 2D 光照能力：暗场叠加（默认）或需显式启用的乘法离屏光照缓冲、点光源/聚光灯/贴图投影灯与平行方向光、加/减/混合三种混合模式、按图层划分的光照与阴影掩码、精确与柔化可见性多边形阴影及阴影着色，以及 GPU/CPU 切线空间法线贴图精灵着色。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/lights2d"
```

## Overlay 叠加与乘法光照缓冲

创建带有 `Ambient` 环境光、`Lights` 与可选 `DirectionalLights` 的 `Scene`，在 `Canvas.Draw` 中绘制完受光 2D 世界后调用 `Draw`：

```go
torch := lights2d.NewLight(160, 120, 180, core.RGB(0xffc478))
torch.CastShadows = true
torch.ShadowSoftness = 8
torch.ShadowColor = core.RGBA(0x281048, 0.6)

flashlight := lights2d.NewLight(240, 140, 260, core.RGB(0xdcebff))
flashlight.ConeAngle = 0          // 弧度：0 为 +X，pi/2 为 +Y
flashlight.ConeSpread = math.Pi / 3
flashlight.CastShadows = true

moonlight := &lights2d.DirectionalLight{
	Angle:       math.Pi / 6,
	Color:       core.RGB(0x5278b8),
	Energy:      0.4,
	MaxDistance: 200,
	CastShadows: true,
}

lighting := &lights2d.Scene{
	Ambient:           core.RGBA(0x141a2c, 0.85),
	Lights:            []*lights2d.Light{torch, flashlight},
	DirectionalLights: []*lights2d.DirectionalLight{moonlight},
}

// 在 Canvas.Draw 中绘制完受光世界图层之后：
lighting.Draw(d, worldBounds)
```

- **Overlay 叠加（`Mode: lights2d.Overlay`，零值即默认）**：不使用离屏缓冲，直接以 source-over 把 `Ambient` 作为暗场色调绘制，再叠加各光源，节省内存与填充率，适合低功耗设备。在 `Overlay` 模式下，当 `Scene.LightComposite` 未设置（零值 `0`）时默认使用加法混合 `core.CompositeLighter`；可直接赋值 `core.CompositeScreen` 或调用 `lighting.SetLightComposite(core.CompositeSourceOver)` 自定义，并用 `lighting.EffectiveLightComposite()` 查询当前生效模式。
- **乘法光照缓冲（`Mode: lights2d.Multiply`，需显式启用）**：`Scene.Draw` 将 `Ambient`（作为按其 Alpha 缩放的不透明基底光色，因此 `Ambient` 为零时光照范围以外全黑）与全部活跃光源渲染到按内容哈希缓存的离屏光照缓冲（`core.OffscreenCanvas`），再用 `core.CompositeMultiply` 叠乘到受光图层上。色彩相乘表现真实（红光照在蓝墙上保持暗沉而非泛粉白），且静态帧直接复用缓存离屏表面无需重绘。可设置 `Scene.BufferScale`（如 `0.5`）在移动 GPU 上以半分辨率渲染光照缓冲。由 `*.scene.yaml` 构建的场景保持 `Overlay` 默认值，其 `ambientColor` 仍表示暗场色调；如需启用，在 Go 中设置 `built.Lights2D.Mode = lights2d.Multiply`（`SyncLights2D` 会保留该模式）。
- **点光源、聚光灯、贴图光源与平行方向光**：
  - `NewLight(x, y, radius, color)` 创建默认启用的全向点光源，`Intensity: 1`，二次衰减 `Falloff: 2`。
  - 将 `ConeSpread` 设为 `(0, 2*math.Pi)` 即可变为方向聚光灯，沿 `ConeAngle` 做 smoothstep 角度衰减（以 16 层同心嵌套径向渐变扇形近似）。
  - 设置 `Light.Texture` 可用投影贴图（cookie）替代解析径向渐变，以 `(X, Y)` 为中心、按 `ConeAngle` 旋转、受 `Color` 与 `Intensity` 染色，并按 `TextureScale` 缩放（`<= 0` 默认为 `1`）。
  - `DirectionalLight{Angle, Color, Energy, MaxDistance}` 沿 `Angle`（弧度：`0 = +X`、`pi/2 = +Y`）照亮整个视口，并在遮挡体后方投射最长 `MaxDistance`（`<= 0` 时覆盖视口对角线）的平行阴影。设置 `Disabled: true` 可关闭平行光，零值结构体字面量默认即生效。
- **混合模式（`Blend`）**：可将 `Light.Blend` 或 `DirectionalLight.Blend` 设为 `BlendAdd`（默认加法）、`BlendSubtract`（减法扣暗，下限钳制在 `0`）或 `BlendMix`（按源覆盖混合至光源色）。
- 可通过 `light.AttenuationAt(x, y)`、`scene.EvaluateAt(x, y)` 或 `scene.EvaluateAtMask(x, y, itemMask)` 在 CPU 侧查询任意世界坐标的精确照度。

| 改造前（`Mode: Overlay`） | 改造后（`Mode: Multiply` 光照缓冲） |
| --- | --- |
| ![改造前：Overlay 叠加光照](../../screenshots/lights2d-dungeon/before.png) | ![改造后：乘法光照缓冲、柔化着色阴影、窗框投影、方向光与减法光](../../screenshots/lights2d-dungeon/after.png) |

## 按图层划分的光照与阴影掩码

使用 32 位位掩码保护不受光图层，或将不同光源与阴影隔离到指定图层：

- **`scene.Layer.LightMask`**（通过 `NewLayer`、`NewParallaxLayer` 或未显式设置的结构体字面量默认为 `1`）：调用 `layer.SetLightMask(0)` 可显式将图层设为**不受光**，调用 `layer.SetLightMask(1 << 1)` 可分配自定义掩码位。`scene.Scene.DrawLit(d, drawLight)` 按图层原有顺序绘制：`EffectiveLightMask()` 相同的相邻世界图层绘制完后一起受光，不受光世界图层（`EffectiveLightMask() == 0`）与 `SpaceScreen` 屏幕图层保持原位且不受光照。位于不受光内容或前一组受光图层之上的一组图层会在离屏表面中受光（相机有尺寸时），光照不会压暗其下方已绘制的内容。
- **`Light.ItemMask` / `DirectionalLight.ItemMask`**：为 `0` 时照亮全部受光图层；非零时仅照亮掩码有公共位的图层/对象（`Scene.DrawMask(d, bounds, mask)`）。
- **`Light.ShadowMask` / `DirectionalLight.ShadowMask`** 与 **`Occluder.LightMask`**：遮挡体的零值 `LightMask` 默认为 `DefaultLightMask`（`1`）。光源 `ShadowMask == 0` 时测试所有遮挡体；非零时仅测试有效 `LightMask` 有公共位的遮挡体。
- 在 `*.scene.yaml` 中，可在图层与对象上设置 `lightMask`（场景 `version: 4`；对象设为 `0` 表示不受光，并在所在图层的光照之后立即绘制，如发光符文），也可在 `occluder2d` 组件上设置（组件 `version: 2`）。`BuiltScene.Draw` 与编辑器的光照预览按与 `DrawLit` 相同的方式保持图层顺序。

## 可见性多边形阴影遮挡体、阴影着色与柔化阴影

通过 `RectOccluder`、`PolygonOccluder` 或 `SegmentOccluder` 将墙体、柱子或瓦片碰撞体加入 `Scene.Occluders`：

```go
wall := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 200, Y: 90}, Size: core.Size{Width: 48, Height: 64}})
wall.LightMask = 1

lighting.Occluders = []lights2d.Occluder{
	wall,
	lights2d.SegmentOccluder(lights2d.Segment{
		A: core.Point{X: 80, Y: 180},
		B: core.Point{X: 160, Y: 180},
	}),
}
```

对于瓦片地图，[`tileshape.View`](tileshape.md) 会把实心格子与逐瓦片碰撞形状合并为遮挡体，投下相同的阴影而线段少得多：设置 `lighting.Occluders = view.Occluders()`，地图改变后再设置一次。

- **柔化阴影（`ShadowSoftness`）与 GPU 1D 阴影贴图滤波（`ShadowFilter`）**：
  - 将 `Light.ShadowFilter` 或 `DirectionalLight.ShadowFilter` 设为 `ShadowFilterPCF5`（5 采样加权 PCF）或 `ShadowFilterPCF13`（13 采样高斯 PCF），并通过 `ShadowFilterSmooth` 控制半影宽度（`Light` 为极坐标阴影贴图每步纹素数，`DirectionalLight` 为世界点数；`<= 0` 默认为 `1`）。两者均使用紧凑的 16 位 RG8 1D 阴影距离贴图在 Kage 着色器中采样，呈现无色带伪影的平滑半影（点/聚光灯在 `±π` 接缝处无缝环绕，方向光无需分配整视口离屏画布），并在 `nsgo_noshader` 构建上保留确定性 CPU 回退。对于启用了 `MaxDistance > 0` 的 `DirectionalLight`，每个 1D 列记录单个 `[fStart, fEnd + MaxDistance]` 阴影区间（单面墙或重叠墙完全精确；同一射线方向上相距较远的多面墙会合并为一个区间）。
  - 当 `ShadowFilter` 为 `ShadowFilterNone` 时，原有的 `ShadowSoftness` 保持向后兼容（`Light` 采样 7 个偏移可见多边形，`DirectionalLight` 采样 5 个偏移方向）。
- **阴影着色（`ShadowColor`）**：将 `Light.ShadowColor` 或 `DirectionalLight.ShadowColor` 设为非透明色，即可为光源覆盖范围内的受遮挡区域着色，而不是只留下纯黑阴影。
- **全局关闭阴影**：设置 `Scene.DisableShadows` 可以让所有光源跳过遮挡计算而不改动各自的 `CastShadows`，低画质预设就是这样做的（`lights.DisableShadows = !preset.Shadows`，见 [quality](quality.md)）。`Draw`、`DrawMask`、`EvaluateAt`、`EvaluateAtMask`、`ShadeNormalMap` 与 `NormalSprite` 都会遵循它。

也可以直接调用几何辅助函数实现潜行视野、视线判断或战争迷雾：

| 函数 | 用途 |
| --- | --- |
| `VisibilityPolygon(origin, radius, occluders)` | 计算从 `origin` 出发在 `radius` 范围内的有序 2D 可见多边形。 |
| `Visible(origin, target, occluders)` | 判断 `origin` 到 `target` 的连线是否被遮挡体阻断。 |
| `LineOfSight(&occluders)` | 以 `ai.LineOfSight` 的形式返回针对这些遮挡体的 `Visible`，让它们同样遮挡 AI 感知（[ai](ai.md#感知)）。 |
| `PointInPolygon(p, poly)` | 测试点 `p` 是否位于可见多边形内。 |
| `scene.BuildOccluderSDF(bounds, resolution)` | 按需构建 `*OccluderSDF`，记录场景遮挡体的精确有符号距离（闭合多边形内部为负、边缘为零、外部为正，开放线段为非负无符号距离）。可通过 `sdf.SampleSDF(x, y)` 在 CPU 上查询，或将 `sdf.ImageSource()`（按 `sdf.MaxDist()` 归一化的 16 位 RG8 纹理，Alpha 为 255）绑定到自定义 Kage 着色器中实现光线步进软阴影、2D AO 或 2D 全局光照。 |

## 法线贴图精灵（GPU Kage 着色器与 CPU 回退）

可以用 `texseam.Height` 从灰度图生成高度图，再用 `texseam.Normal` 生成精灵法线图。精灵应使用 `texseam.Clamp`，这样模糊和有限差分取样不会从相对边缘循环过去；绿色通道用 `texseam.GreenDown`，即 `lights2d` 解码的屏幕 y 向下约定。结果以 `(128, 128, 255)` 表示平面的切线空间法线。在命令行中，`game tex -normal -sprite sprite.png` 用同样的钳制取样和绿色通道向下约定写入 `<name>_normal.png`。

为像素画或手绘 2D 精灵配上一张切线空间法线贴图（`*image.NRGBA`），即可获得随光源方向与高度变化的立体高光与凹凸感：

```go
knight := lights2d.NewNormalSprite(diffuseImg, normalMapImg)
knight.X = 160
knight.Y = 120
knight.LightZ = 48 // Light.Height <= 0 时的默认虚拟 Z 高度

// 在 Canvas.Draw 中：
knight.Draw(d, lighting)
```

- **GPU Kage 着色器（默认）**：`NormalSprite.Draw` 默认通过 `NormalMapShader()` 与 `Drawing.SetShader` 在 GPU 上单通道评估最多 `MaxGPUNormalLights`（`32`）个重叠点/聚光灯（遵循逐光源 `Height`、`ConeAngle`、`ConeSpread`、`Falloff`、`Blend`、`ItemMask` 及支持 `ShadowFilterPCF5`/`ShadowFilterPCF13` 的 1D 阴影贴图）与 `MaxGPUDirectionalLights`（`4`）个平行方向光（含 1D 线性阴影贴图），通过绑定到 `image2` 的紧凑 1D 阴影距离图集在阴影激活时保持 GPU 渲染，仅在像素或阴影输入变动、或调用 `Invalidate()` 时重新上传纹理。也可以直接用 `scene.NormalMapPaint(normalSrc, x, y, w, h, lightZ, itemMask)` 为图集精灵或 `core.ImageSource` 绑定同一 Kage 着色器。
- **自动 CPU 回退**：在不支持着色器的构建（`nsgo_noshader`）、设置 `NormalSprite.PreferCPU = true`，或直接调用 `NormalSprite.ImageSource(scene)` / `ShadeNormalMap` / `ShadeNormalMapWithOccluders` / `scene.ShadeNormalMap` / `scene.ShadeNormalMapMask` 时，会自动走带缓存的 CPU 着色路径（支持精确射线硬阴影与 PCF5/PCF13 1D 阴影贴图滤波）。

## 在场景文件中编排光源与遮挡体

可以直接在 `*.scene.yaml` 场景文件中声明 `ambientColor`、图层与对象 `lightMask`、`light2d` 第 2 版组件（点光源、聚光灯、贴图光源、平行光、混合模式、阴影颜色与柔化、法线高度、物体/阴影掩码）以及带 `lightMask` 的 `occluder2d` 矩形/多边形/瓦片地图遮挡体，并在 [`game/editor`](editor.md#内置-2d-光照与遮挡体组件887) 中通过实时光照预览与交互手柄进行编辑。现有 `version: 1` 的 `light2d` 组件保持向后兼容。`sceneformat.Build` 会将其构建为 `BuiltScene.Lights2D`，`BuiltScene.Draw` 按每个世界图层的 `LightMask` 施加光照，并在光照之后绘制不受光图层与不受光对象。
