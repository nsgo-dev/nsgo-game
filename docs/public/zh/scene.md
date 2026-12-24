---
title: scene
description: 世界层与屏幕层、点击检测、场景栈和转场。
group: 核心概念
order: 20
---

`game/scene` 按顺序组合世界空间与屏幕空间图层，在视图坐标中对精灵和自定义绘制项做命中测试，并管理场景生命周期、叠加栈和过渡动画。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/scene"
```

## Scene、图层与 Drawable

`Scene` 持有一个共享的 `*tilemap.Camera` 和一组按 `Order` 稳定升序绘制的 `*Layer`。每个图层可以运行在 `SpaceWorld`（受 `Scene.Camera` 变换）或 `SpaceScreen`（直接以视图坐标绘制，适合 HUD）：

```go
sc := scene.NewScene(cam)

terrain := sc.AddLayer(scene.NewLayer("terrain", scene.SpaceWorld, 0))
terrain.AddTilemap(levelMap)

actors := sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 10))
actors.AddBatch(actorBatch)

hud := sc.AddLayer(scene.NewLayer("hud", scene.SpaceScreen, 100))
hud.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
	drawMinimap(d)
}))
```

- **图层项**：通过 `AddTilemap`、`AddTileLayer`、`AddBatch`、`AddDrawable` 或显式 `AddItem(scene.Item{...})` 添加。同一图层内的各项按 `Z` 稳定升序绘制。
- **视差、自动滚动、滚动边界、平铺重复与 `FollowViewport`**：`SpaceWorld` 图层支持 `ParallaxX` / `ParallaxY` 视差滚动系数（`0` 固定不随相机平移，`0.5` 以半速滚动，`1.0` 与相机同步，大于 `1.0` 用于滚动更快的前景层；可通过 `scene.NewParallaxLayer` 或 `Layer.SetParallax` 配置）、`OffsetX` / `OffsetY`，以及通过 `AutoscrollX` / `AutoscrollY` 实现持续漂移（由 `Layer.Step(dt)` 和 `Scene.Update(dt)` 推进，并在启用平铺重复时平滑折返到 `[0, RepeatWidth)` / `[0, RepeatHeight)`），配合 `RepeatX` / `RepeatY` 与 `RepeatWidth` / `RepeatHeight` 实现无缝平铺；同时支持通过 `IgnoreCameraZoom`、`IgnoreCameraRotation` 解耦相机缩放与旋转，以及通过可选的 `LimitBeginX`/`LimitBeginY`、`LimitEndX`/`LimitEndY`（`nil` 表示不限制）按轴约束视差滚动范围。`SpaceScreen` 图层可开启 `FollowViewport: true` 并配置 `FollowViewportScale`（默认为 `1`），在 `Draw` 与 `HitTest` 中一致跟随相机平移、缩放（未设 `IgnoreCameraZoom` 时）和旋转（未设 `IgnoreCameraRotation` 时）。YAML 场景格式（`game/sceneformat`）提供 `parallaxX`、`parallaxY`、`autoscrollX`、`autoscrollY`、`repeatX`、`repeatY`、`repeatWidth`、`repeatHeight`、`ignoreCameraZoom`、`ignoreCameraRotation`、`limitBeginX`、`limitBeginY`、`limitEndX`、`limitEndY`、`followViewport` 和 `followViewportScale`，与 `scene.Layer` 具有一致的相机语义（见[编辑器与场景格式](editor.md)）。
- **图层染色、透明度、变换与整场景着色**：`Layer.Tint` 与 `Layer.Opacity`（通过 `NewLayer`、`NewParallaxLayer` 或 `Layer.SetOpacity` 配置；结构体字面量上的零值默认为不透明 `1`）会与图层内每个精灵、瓦片地图和自定义 `Drawable` 的颜色与透明度相乘；`Scene.Tint` 则一次为整张场景的所有图层统一着色（适合夜景调色或全屏受击闪烁）。`Layer.Scale`（通过 `Layer.SetScale` 配置，结构体字面量零值默认为 `1`）与 `Layer.Rotation`（顺时针弧度）变换图层内容，并在 `HitTest` 中按精确逆变换判定。macOS 实机截图（云层着色与可继承对象 `modulate` / 仅自身 `selfModulate` 对比）：[染色前](../../screenshots/scene-modulate/before.png)、[染色后](../../screenshots/scene-modulate/after.png)。
- **可见层与多场景分屏（`SplitScreen`）**：设置 `Layer.VisibilityLayers`（32 位位掩码，`0` 表示在所有视口中可见）并与 `Scene.CullMask` 或每个视口的 `SplitViewport.CullMask` 匹配，即可让特定玩家标记或小地图图层仅在对应分屏视口中绘制与响应命中测试。每个 `SplitViewport` 还可设置独立的 `Scene *Scene`（同步作用于 `Draw`、`HitTest`、`HitTestAll`、`DispatchPress` 与 `DispatchTouch`）、逐视口 `DrawLit func(d *core.Drawing, mask uint32)` 2D 光照回调以及隔离的逐视口 `Shader core.ShaderPaint`，且不会向相邻视口泄漏裁剪、变换、着色器或相机状态。在 `game.yaml` 的 `visibilityLayers` 下声明可读名称，即可在 YAML 场景中用 `visibilityLayers` 引用。
- **图层遮罩、混合与滤镜栈（`Layer.Mask`、`Layer.Blend`、`Layer.Filters`）**：设置 `Layer.Mask`（`*sprite.Mask`，支持几何遮罩、`PathMask`、`AlphaMask` 及 `Inverse` 反向镂空）可在图层坐标系内统一裁剪整层绘制与 `HitTest`；设置 `Layer.Blend`（`core.CompositeOp`）可使用任意 W3C 混合模式合成图层（直接绘制与开启 `Layer.Isolate` / `Layer.CacheAsTexture` 时均生效）；附加 `*sprite.FilterStack`（`DropShadowFilter`、`GlowFilter`、`BlurFilter`、`ColorMatrixFilter`、`ChainFilter`）可将整个图层先合成到一张可复用的带溢出边距离屏画布再统一执行滤镜，使重叠精灵自然隔离、不会彼此叠加阴影且滤镜溢出永不裁剪。销毁图层时调用 `Layer.DisposeFilters()`；`-tags nsgo_noshader` 下安全降级且不发出着色器指令。
- **离屏子树合成（`CanvasGroup`、`Layer.Isolate`、`clipChildren`）**：使用 `scene.CanvasGroup`（或设置 `Layer.Isolate = true`）将重叠精灵、瓦片地图或自定义绘制项以完整内部不透明度先渲染到有界逐帧 `core.OffscreenCanvas`，再统一应用 `Alpha`、`Tint`、`Blend`（`core.CompositeOp`）、可选 `ColorMatrix` 或自定义 `Shader`（通过 `Drawing.SetShader` 传入 `*core.ShaderPaint`）一次合成，消除半透明重叠区域的双重混合伪影。YAML 场景对应提供 `ObjectDoc.CanvasGroup`（`canvasGroup`）、`LayerDoc.Isolate`（`isolate`）以及 Godot 风格的 `ObjectDoc.ClipChildren`（`clipChildren: disabled | only | andDraw`）：`"only"` 通过 `core.OffscreenCanvas` 与 `CompositeDestinationIn` 将子孙子树裁剪到父对象的非透明 Alpha 区域而不绘制父对象自身，`"andDraw"` 则在被裁剪的子树后方继续绘制父对象（同步约束 `HitTest` 并支持多层嵌套）。
- **常驻纹理缓存（`CachedGroup`、`Layer.CacheAsTexture`）**：将静态 2D 子树一次性烘焙到常驻 `*core.OffscreenImage`（提供 `*core.Scope` 时；为 `nil` 时回退为常驻 `core.OffscreenCanvas`），后续帧直接贴图而不再重复触发子树绘制回调，直到调用 `Invalidate()` / `Layer.InvalidateCache()` 或边界、缩放、DPI、`ContentVersion` 发生变化。清理时调用 `CachedGroup.Release()` / `Close()`、`Layer.ReleaseCache()`、`Scene.ReleaseCaches()` 或 `BuiltScene.Close()`。YAML 场景对应提供 `LayerDoc.CacheAsTexture`（`cacheAsTexture`）与 `CanvasGroupDoc.CacheAsTexture`（`cacheAsTexture`）。
- **帧中后缓冲快照（`BackBufferCopy`）**：在图层任意 Z 位置放置 `scene.BackBufferCopy`（支持 `BackBufferCopyViewport`、`BackBufferCopyRect` 与 `BackBufferCopyDisabled`，YAML 对应 `ObjectDoc.BackBufferCopy`），将此前已绘制的所有图层与项快照到有界逐帧 `core.OffscreenCanvas` 并无损回贴，同时通过 `BackBufferCopy.Image()`（或 `BuiltScene.BackBufferImage(objectID)` / `BuiltObject.BackBufferImage()`）把捕获的 `core.ImageSource` 暴露给同帧后续的 `DrawShader` 绘制项，而不影响后方绘制的前景层与 HUD。
- **离屏 2D `SubViewport`（渲染纹理）**：使用 `scene.NewSubViewport(w, h)`（或 `scene.NewSubViewportWithScope(cx, w, h)` 将常驻 `*core.OffscreenImage` 生命周期绑定到 `cx` 的子作用域）将自定义绘制（`Render`）、场景（`RenderScene`）或 2D 受光场景（`RenderSceneLit`）渲染到离屏表面，支持配置 `Scale`、`ClearColor`（含透明 `0`）、`Filter`（`SubViewportFilterLinear` / `SubViewportFilterNearest`）、`UpdateMode`（`SubViewportUpdateAlways`、`SubViewportUpdateWhenDirty`、`SubViewportUpdateOnce`、`SubViewportUpdateDisabled`）与可选 `Shader`。通过 `ImageSource()` 可将其绑定到精灵、UI 或另一场景，通过 `Draw(d, dstBounds)` 绘制，通过 `ToLocal` / `ToWorld` 将父画布指针坐标映射到视口或世界坐标，通过 `Resize(w, h)` 调整尺寸，并可通过 `Close()` 提前释放。
- **Y 轴排序（`DepthSort = scene.SortY`）**：将精灵、自定义 `Drawable` 以及开启了 `YSort: true` 的 `tilemap.TileLayer` 中的可见瓦片合并到同一份稳定绘制列表中按 Y 升序绘制（支持 `SortKey` / `SpriteSortKey` 自定义键以及逐瓦片 `sort_origin_y` 偏移），并完整保留 `Batch.Shader`、`Batch.ColorMatrix`、`Batch.ReduceFlashes` 以及整批 `Batch.Filters` 隔离。位于 Y 排序图层之前的普通瓦片层绘制在精灵后方，位于其后的普通瓦片层（如屋顶）绘制在精灵前方；也可通过 `AddTileLayer(m, layer)` 将单个瓦片层绑定到指定场景图层。YAML 场景（`game/sceneformat`）还支持 `topLevel`（跳过父级变换但保留生命周期、可见性与数据层继承）、`zAsRelative`（沿层级传播 `BuiltObject.WorldZ`）、图层与子树级 `ySort` / `ySortOrigin`（与 `BuiltLayer.Map` 的 Y 排序瓦片行交错绘制并保持 `BuiltScene.HitTest` 精确逆序），以及内置的 `remote_transform2d` 组件用于防循环的跨图层选择性变换同步。
- **`Drawable`**：封装自定义 `Draw`、`Update`、`Hit`、`OnPress` 和 `OnTouch` 回调，自带 `Z` 与 `Visible` 字段。零值的 `Visible` 为 `false`，建议用 `scene.NewDrawable(fn)` 创建。
- **`Scene.Update(dt)`** 按图层顺序推进 `Camera`、图层自动滚动（`Layer.Step`）、瓦片地图和自定义 `Drawable`；**`Scene.Draw(d)`** 绘制所有匹配 `Scene.CullMask` 的可见图层，并在完成后恢复 `d` 的变换与画笔状态。
- **2D 相机跟随支架与创伤震动**：将 `Scene.Camera` 与 `tilemap.CameraRig` 搭配使用，即可获得拖拽边距（`DeadZone` / `DragMargins`）、速度前瞻、目标偏移、独立的位置/旋转/缩放平滑以及边界平滑过渡，并用 `Camera.AddTrauma` 叠加基于平滑噪声的位移与滚转震动（见 [tilemap](tilemap.md#跟随支架camerarig)）。YAML 场景文件可在 `camera.follow` 和 `camera.shake` 中声明这些参数，并通过 `BuiltScene.NewCamera()` 与 `BuiltScene.NewCameraRig(cam)` 构建运行时实例。

## 命中测试与输入派发

`Scene.HitTest(p)` 按绘制的逆序（最高 `Layer.Order` 优先，再按最高项/精灵 `Z` 优先）测试视图坐标点 `p`：`SpaceWorld` 图层会先经由 `Camera.ViewToWorld` 转换，`SpaceScreen` 图层则直接在视图坐标下判定：

```go
if hit, ok := sc.HitTest(ev.Position); ok {
	if hit.Sprite != nil {
		selectUnit(hit.Sprite, hit.Point)
	}
}
```

需要获取穿透所有层的命中列表时，使用 `HitTestAll(p)`（按从顶层到底层排序）。

### 自定义命中区域与回调

默认情况下，精灵使用其变换后的未裁剪画框做命中测试（`SpriteContains` / `SpriteToLocal`）。可用 `SetSpriteHit` 覆盖判定形状或绑定按压/触摸回调（用 `ClearSpriteHit` 移除）：

```go
sc.SetSpriteHit(&coinSprite, scene.HitOptions{
	Hit: scene.SpriteLocalHit(&coinSprite, scene.CircleHit(core.Point{X: 8, Y: 8}, 7)),
	OnPress: func(hit scene.HitResult, ev core.PressEvent) {
		collectCoin()
	},
})
```

内置的 `HitFunc` 辅助函数包括 `RectHit(bounds)`、`CircleHit(center, radius)`、`PolygonHit(vertices...)`、`SpriteLocalHit(sp, local)`、`AlphaHit(atlas, sp, alphaThreshold)` 与 `AlphaHitAffine(atlas, frame, world, alphaThreshold)`。`SpriteToLocal` 与 `AlphaHit` 会求逆精灵完整的 2D 仿射变换，完整遵循裁剪偏移、原点、旋转、缩放、`SkewX`/`SkewY` 以及精灵/帧翻转（`alphaThreshold == 0` 默认为 `1`）。设置 `HitOptions{Ignore: true}` 或 `EventMode: scene.EventNone` 可将装饰性对象排除在命中测试之外；`EventPassive` 会跳过自身命中而保留 `BuiltScene` 子树接收事件的能力。

调用 `sc.DispatchPress(ev)` 和 `sc.DispatchTouch(ev)` 可直接把视图事件派发给最顶层的可交互命中目标（装饰性无处理器项及 `EventNone`/`EventPassive` 项会自动穿透；若目标只设置了 `OnPress` 而未设置 `OnTouch`，`DispatchTouch` 会在 `TouchStart` 时回退调用 `OnPress`）。

### 有状态指针生命周期、捕获与光标提示

使用 `d := sc.NewPointerDispatcher()`（或在 `*sceneformat.BuiltScene` 上调用 `built.PointerDispatcher()`）可获得多指针的 `PointerDown`、`PointerUp`、`PointerMove`、`PointerEnter`、`PointerLeave`、`PointerCancel` 与 `PointerWheel` 派发，支持 `EventMode`（`EventAuto`、`EventPassive`、`EventNone`）、指针捕获（`Capture(pointerID, target)`、`ReleaseCapture(pointerID)`）、`StopPropagation()` / `StopImmediatePropagation()` 以及悬停/拖拽光标解析 `Cursor() core.Cursor`：

- **悬停与拖拽捕获**：在重叠目标间移动时会触发精确的 `PointerEnter`/`PointerLeave` 转换（含悬停目标隐藏或切换为 `EventNone` 的情况）。调用 `Capture(pointerID, target)` 后，即使拖离目标范围，后续移动、抬起与取消事件仍直接路由至 `target`，并在 `PointerUp`/`PointerCancel` 时自动释放捕获并同步释放位置处的悬停状态。
- **`sceneformat.BuiltScene` 层级传播与精确拾取**：`BuiltScene.HitTest` / `HitTestAll` 支持保留式 `graphics2d` 矢量图形（含镂空洞与描边）、凹多边形/多镂空洞/反转 `polygon2d`、开放/闭合/虚线 `line2d` 折线描边（含宽度曲线与端点帽，排除 alpha=0 的 `antialiased` 羽化带）、`Sprite.Frame.Shapes`、可选 Alpha 阈值像素拾取（`HitMode` / `AlphaHitThreshold`）、非居中原点下的翻转精灵以及 `RepeatX`/`RepeatY` 平铺层。`BuiltScene.PointerDispatcher()` 沿 `BuiltObject.Parent` 链按 `capture -> target -> bubble` 顺序传播事件，提供祖先感知的 `PointerEnter`/`PointerLeave` 与可继承的 `Cursor` 提示。

## Manager、场景栈与过渡动画

`Manager` 在父级 `*core.Scope` 下管理 `*Controller` 场景栈。每个进入的场景都会在 `Enter(cx)` 中获得独立的子 `*core.Scope`，在该子作用域下创建的循环、信号、计时器和音频会在场景退出时自动释放：

```go
mgr := scene.NewManager(cx)

play := &scene.Controller{
	Scene: gameScene,
	Enter: func(scx *core.Scope) {
		// 归属本场景子作用域的资源
		startLevelMusic(scx)
	},
	Pause:  func() { pauseSimulation() },
	Resume: func() { resumeSimulation() },
	Exit:   func() { cleanupLevel() },
	Update: func(dt time.Duration) {
		gameScene.Update(dt)
	},
}

pauseMenu := &scene.Controller{
	Scene:       pauseScene,
	Transparent: true, // 在下方继续绘制被暂停的场景
}

mgr.Switch(play, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
// 带或不带过渡动画压入叠层（主场景保持存活在下方）：
mgr.PushWithTransition(pauseMenu, scene.Slide(250*time.Millisecond, scene.DirectionUp))
// 带过渡动画弹出，结束后退出暂停界面并恢复主场景：
mgr.PopWithTransition(scene.Slide(250*time.Millisecond, scene.DirectionDown))
```

### 过渡动画

向 `mgr.Switch(next, tr)`、`mgr.Reload(tr)`、`mgr.PushWithTransition(next, tr)` 或 `mgr.PopWithTransition(tr)` 传入 `*Transition`：

| 构造函数 | 视觉效果 |
| --- | --- |
| `Fade(d, color)` | 前半段将旧场景淡出到 `color`，后半段从 `color` 淡入新场景（`color` 为透明或 0 时直接交叉淡化）。 |
| `Crossfade(d)` | 在 `d` 时长内直接从旧场景交叉淡化到新场景。 |
| `Wipe(d, dir)` | 沿 `DirectionLeft`、`DirectionRight`、`DirectionUp` 或 `DirectionDown` 方向擦除切换。 |
| `Slide(d, dir)` | 新场景沿 `dir` 滑入覆盖静止的旧场景（执行 `PopWithTransition` 时则将弹出的叠层沿 `dir` 滑出，露出下方静止的场景）。 |
| `Push(d, dir)` | 旧场景与新场景沿 `dir` 同步平移推入（房间卷屏风格）。 |
| `Iris(d, center, out)` | 以 `center`（归一化 `[0, 1]` 或画布点坐标）为圆心的圆形虹膜擦除，`out: true` 向外展开、`out: false` 向内收缩，最大半径覆盖最远角点。 |
| `ClockWipe(d, startAngle)` | 从 `startAngle` 弧度起顺时针旋转 `2π` 的钟面扇形擦除。 |
| `Dissolve(d, maskImage, feather)` | 基于离屏场景捕获的亮度/渐变遮罩（`maskImage` 非 nil）或确定性噪声溶解，羽化宽度 `feather` 取值 `[0, 1]`；在 `-tags nsgo_noshader` 构建下自动回退为交叉淡化。 |
| `ShaderTransition(d, program, uniforms)` | 将旧场景（`image0`）与新场景（`image1`）捕获到可复用离屏输入并用自定义 Kage `*core.ShaderProgram` 渲染（声明了 `Progress` 时自动填充）；`program` 为 nil 时回退为交叉淡化。 |
| `CustomTransition(d, draw)` | 按缓动后的 `progress`（`[0, 1]`）调用自定义绘制函数，并传入 `drawOld` 与 `drawNew`。 |

可将 `tr.Curve` 设为任意 `core.Curve` 缓动曲线。过渡进行期间（`mgr.Transitioning()` 为 `true`），新场景会立即进入，旧场景保留至过渡结束再退出并销毁其子作用域（`PopWithTransition` 在弹出叠层退出后再恢复下方场景；空栈或仅剩单个场景时 `PopWithTransition` 安全无操作）。

在 `gameloop.Loop` 和 `core.Canvas` 中驱动管理器：

```go
// 在 Loop.Update 中：
mgr.Update(dt)

// 在 Canvas.Draw 中（自动订阅场景切换与过渡帧）：
mgr.Draw(d, size, alpha.Get())
```

### 后台加载场景（`SwitchWhenLoaded`）与重启（`Reload`）

要在后台加载关卡场景文件及其全部依赖后再切换，先通过 `AddScene` 将场景注册到 `assets.Group`，再调用 `mgr.SwitchWhenLoaded`：

```go
levelGroup := assetsMgr.Group("level2").
	AddScene("level2", "scenes/level2.scene.yaml", nil)

mgr.OnLoadError = func(err error) { showLoadError(err) }
mgr.LoadingView = func(cx *core.Scope, g scene.Loader) core.Node {
	return assets.LoadingScreen{Manager: assetsMgr, Group: g.Name(), Title: "正在加载关卡…"}
}

mgr.SwitchWhenLoaded(levelGroup, func() *scene.Controller {
	built, _ := levelGroup.Scene("level2")
	return newLevelController(built)
}, scene.Fade(250*time.Millisecond, core.RGB(0x000000)))
```

`SwitchWhenLoaded` 会在 `levelGroup` 加载完成前保持当前场景运行（若设置了 `Manager.LoadingView`，会在 `Manager.View` 中挂载加载视图），加载完成后在引擎 goroutine 上调用 `next` 并带 `transition` 切换。`mgr.Loading()`、`mgr.LoadingGroup()` 与 `mgr.LoadErr()` 均为响应式访问器，供自定义加载界面订阅。若加载失败，会触发 `OnLoadError` 并保留当前场景；若在完成前调用了 `Switch`、`Push`、`PushWithTransition`、`Pop`、`PopWithTransition`、`Reload`、新的 `SwitchWhenLoaded` 或 `ReleaseGroup`，挂起的切换会被取消。

调用 `mgr.Reload(transition)` 可重启栈顶活动控制器：退出栈顶控制器（销毁其子 `*core.Scope`）并在新的子作用域中重新进入它，可选带过渡动画，同时不影响栈中位于其下方的场景。

如需以确定性排序列表查看 YAML 场景文件所需的全部资源（包括实例化和继承的场景、瓦片地图、图块集、分块文件夹、图片、图集、材质、2D 与 3D 粒子发射器、粒子特效及其引用的发射器文件、模型、声音与骨骼），可调用 `sceneformat.Dependencies(doc, scenes)` 或运行 `go tool game deps <scene>`。对于使用 [`game/scenemodel`](scenemodel.md) 构建的 3D 场景，材质文件可直接引用 `.ktx2` 纹理，glTF 模型可使用 `KHR_texture_basisu`，使纹理经由 `render3d.LoadKTX2` 压缩上传，而无需在 CPU 上解码 PNG 或 JPEG。

## 3D 视图上的 2D 图层（`Overlay3D`）

`Overlay3D` 在透明的 `core.Canvas` 中绘制 2D 屏幕空间图层（`SpaceScreen`）、独立的 `*sprite.Batch` 与自定义绘制回调，并直接叠放在 3D `gpu.View` 之上（同时位于 `gpu.ViewProps.Children` 中原生 NSGo HUD 视图之下）：

```go
ov := scene.NewOverlay3D(cx)
ov.Scene = hudScene      // 仅绘制可见的 SpaceScreen 图层（自动跳过 SpaceWorld 图层）
ov.AddLayer(crosshair)   // 额外的 2D 图层，按 Layer.Order 稳定升序合并绘制
ov.AddBatch(markerBatch) // 在图层之上绘制的独立精灵批次
ov.Viewport = &screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}

// 直接叠放在 3D gpu.View 之上：
return ov.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady:     onReady,
	OnFrame:     onFrame,
	Children:    nativeHUDViews, // 渲染在 2D 叠加画布之上
})
```

- **绘制顺序**：`Scene` 中可见的 `SpaceScreen` 图层与 `Layers` 中可见图层合并后按 `Layer.Order` 稳定升序绘制，随后按切片顺序绘制 `Batches`，最后在 `Save`/`Restore` 保护下执行 `OnDraw`。设置 `Overlay3D.Backdrop`（例如来自 `game/gameui` 的 `backdropOverlay.Node`）可在 3D `gpu.View` 与 2D 叠加画布之间挂载不拦截指针的背景模糊层。如果自行管理画布，也可直接调用 `Scene.DrawScreenLayers(d)`。
- **透明叠层与虚拟视口**：叠加画布默认无背景填充，透明区域会完整透出下方的 3D 画面，半透明精灵则直接与 3D 画面进行 Alpha 混合。配置 `Viewport` 且 `BarColor` 为零值时，上下/左右黑边区域保持透明而不遮挡 3D 视图；如需绘制不透明黑边，请显式设置 `BarColor`（例如 `core.RGB(0x000000)`）。
- **指针穿透与命中测试**：叠加画布默认设置 `core.PointerEventsNone`，点击和触摸会无阻挡地穿透到下方的 3D `gpu.View`。需要画布直接接收指针事件时可设置 `Interactive: true`（或提供 `OnPress`），也可结合视图尺寸手动调用 `ov.HitTest`、`ov.HitTestAll`、`ov.DispatchPress` 和 `ov.DispatchTouch`。
- **3D 到 2D 投影**：使用 `scene.ProjectToOverlay(cam.ViewProj(), p.X, p.Y, p.Z, viewW, viewH)`（或使用 `ov.Project(cam.ViewProj(), p.X, p.Y, p.Z, windowSize)` 自动转换到 `ov.Viewport` 虚拟坐标）通过列主序视图投影矩阵（例如 `game/scene3d` 的 `cam.ViewProj()`）将 3D 世界坐标投影到 2D 叠加层，便于让血条、准星和标记精准跟随 3D 物体。动态 2D 叠加内容更新后调用 `ov.Invalidate()`（或 `ov.SetHidden(bool)`）即可触发重绘。
## 3D 视图上的原生 HUD（`HUD3D`）

`HUD3D` 将原生 NSGo 视图（`ui.Button`、`ui.Card`、`ui.Badge`、`ui.Progress`、`ui.Switch`、`core.Text` 及自定义 `core.View` 子树）叠放在 3D `gpu.View` 之上，自带安全区缩进、响应式显隐切换与鼠标/触摸穿透：

```go
hud := scene.NewHUD3D(cx)
hud.Padding = core.All(12)

// 装饰性读数：鼠标与触摸直接穿透到下方 3D 场景。
hud.AddPassThrough(scene.HUDTopLeft, ui.Badge{Text: "HP 100"})

// 锚定到安全区角落的交互控件：
hud.AddAt(scene.HUDTopRight, ui.Button{
	Text:    "Pause",
	OnPress: togglePause,
})
hud.AddAt(scene.HUDBottomRight, ui.Button{
	Text:    "Jump",
	OnPress: triggerJump,
})

// 直接叠放在 3D gpu.View 之上：
return hud.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady:     onReady,
	OnFrame:     onFrame,
	OnPress:     pick3DObject,
})
```

- **鼠标与触摸穿透**：HUD 叠层容器使用 `core.PointerEventsBoxNone`，交互式 HUD 控件直接响应点击与触摸，空白区域则将鼠标与触摸事件无阻挡地穿透给下方的 3D 视图。使用 `AddPassThrough`（或 `HUDSlot{PassThrough: true}`）可为装饰性元素（如准星、分数面板）设置 `core.PointerEventsNone`。这也会把槽位内的所有视图排除在命中测试之外，因此用 `AddPassThrough` 放置的按钮永远收不到点击或轻触：交互式控件请用 `AddAt` 添加。`AddAt` 槽位（`HUDFull` 除外）会吸收落在其上的鼠标按键与触摸，并阻止 `OnTouch` 继续冒泡，因此包含 HUD 层、通过 `OnMouseDown` 或 `OnTouch` 旋转相机的视口不会收到只属于 HUD 控件的输入。若同一触摸事件还移动、抬起或按下了槽位之外的手指（iOS 会把同一帧内移动的所有手指放在一个事件里上报），该事件仍会传给视口，因此按住 HUD 按钮不会吞掉另一根手指的旋转拖动；请按 ID 从 `ev.Touches` 中读取视口自己的手指。
- **锚点与自定义布局**：通过 `AddAt`、`AddPassThrough`、`AddSlot` 将控件定位到 9 个安全区锚点（`HUDTopLeft`、`HUDTopCenter`、`HUDTopRight`、`HUDCenterLeft`、`HUDCenter`、`HUDCenterRight`、`HUDBottomLeft`、`HUDBottomCenter`、`HUDBottomRight`）或 `HUDFull`，也可以通过 `Add` / `Children` 直接添加自定义穿透容器。
- **安全区缩进**：默认自动启用 `core.EnvSafeArea` 内边距（并与 `HUD3D.Padding` 叠加），让 HUD 避开刘海、状态栏与底部指示条，并在屏幕旋转时响应式更新；需要关闭时可设置 `IgnoreSafeArea: true` 或调用 `hud.SetSafeArea(false)`。
- **显隐切换**：调用 `hud.SetHidden(true)`、`hud.SetVisible(false)` 或 `hud.Toggle()` 即可隐藏 HUD（应用 `core.DisplayNone` 与 `core.PointerEventsNone`）而无需重新挂载子树；隐藏期间所有点击和触摸都会直接传递给 3D 视图。
- **与 3D 输入容器或 2D 叠层组合**：使用 `hud.Wrap(cx, view3D)` 可将 HUD 作为同级节点 Z 轴叠放在任意已构建的 3D 视图之上（例如外层 `core.View` 监听 `OnMouseDown`、`OnMouseMove` 和 `OnTouch` 实现 3D 镜头旋转的场景），也可以直接将 `hud.Layer(cx)` 放入 `gpu.ViewProps.Children` 并置于 2D 叠加画布之上。

## 在 2D 与 3D 场景之间切换

`Manager.View(opts)` 挂载响应式视图宿主，可在 2D 画布场景（`Controller.Scene` / `Controller.Draw`）与 3D 或原生视图场景（`Controller.View`，例如 `gpu.View` 或 `Overlay3D.View`）之间无缝切换，所有场景共享同一个 `*input.Actions` 与同一个 `*sound.Mixer`：

```go
mgr := scene.NewManager(cx)
actions.WatchKeys(cx) // 无论舞台视图是否持有焦点，按键都会送达 Actions
mgr.Actions = actions // 须在 mgr.View 之前设置：绑定在持久舞台视图上，跨 2D <-> 3D 切换保持生效
mixer := sound.NewMixer(cx, "game.sound") // 建在 Manager 的作用域而非场景的作用域上，切换时音乐不中断
mixer.Music("music").Play(theme, 0) // 在此处启动一次，不归任何场景所有

var overworld2D, dungeon3D *scene.Controller
overworld2D = &scene.Controller{
	Scene: mapScene,
	Update: func(dt time.Duration) {
		if mgr.Actions.JustPressed("enter_3d") {
			mgr.Switch(dungeon3D, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
		}
	},
}
dungeon3D = &scene.Controller{
	View: func(scx *core.Scope) core.Node {
		return ov.View(scx, gpu.ViewProps{
			Style:       core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady:     onReady,
			OnFrame:     onFrame,
		})
	},
	Update: func(dt time.Duration) {
		if mgr.Actions.JustPressed("exit_3d") {
			mgr.Switch(overworld2D, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
		}
	},
}

mgr.Switch(overworld2D, nil)
return mgr.View(scene.HostOptions{
	Alpha:    func() float64 { _ = frameTick.Get(); return alpha },
	Viewport: &viewport,
	Children: persistentHUD,
})
```

- **稳定的 GPU 视图挂载**：每个进入的场景都会获得唯一实例 ID 并通过 `core.Each` 渲染。已挂载的 3D `gpu.View` 表面与 GPU 管线在过渡动画帧之间以及 `Push`/`PushWithTransition`/`Pop`/`PopWithTransition` 压入/弹出 2D 叠加场景（透明或不透明）期间均保持存活不重建，并在场景退出时干净卸载。
- **视图作用域**：传给 `Controller.View` 的 `cx` 是挂载行的作用域，而不是 `Enter` 收到的作用域。场景离开时先运行 `Exit` 并销毁 `Enter` 的作用域，随后在同一次 `Switch`、`Pop` 或过渡步骤中卸载该行以及 `View` 的 `cx` 下创建的一切，两者之间不会运行任何帧或 `OnFrame` 回调。3D 视图每帧读取的状态应在 `View` 中或 Manager 的作用域上创建。
- **跨 2D ↔ 3D 的过渡动画**：纯 2D 场景之间，`Wipe`、`Slide`、`Push`、`Iris`、`ClockWipe`、`Dissolve`、`ShaderTransition` 与 `CustomTransition` 均通过顶层过渡画布直接绘制，与 `Manager.Draw` 保持像素级一致。涉及 `Controller.View` 场景时，`Fade(d, color)` 通过顶层画布淡入淡出 `color`；`Crossfade(d)` 动画化包装层 `Opacity`；`Slide(d, dir)` 与 `Push(d, dir)` 动画化包装层平移变换而不改变 GPU 表面尺寸；`Wipe`、`Iris`、`ClockWipe`、`Dissolve` 与 `ShaderTransition` 回退为平滑交叉淡化；`CustomTransition`（或替换了 `Draw` 的内置过渡）于中点切换并在顶层绘制自定义过渡特效。`Draw` 为 nil 的 `Transition` 在整个 `Duration` 内直接显示新场景，与 `Manager.Draw` 一致。
- **共享输入**：`Manager.View` 在被调用时把 `Manager.Actions` 附加到持久舞台视图，因此要先设置 `Actions`。按键事件只在舞台视图持有焦点时送达：传入 `HostOptions.Ref` 并在挂载后调用其 `Focus()`（焦点与指针锁定随后在每次切换中保持），或像上例那样调用 `Actions.WatchKeys`。`Switch`、`Push`、`PushWithTransition`、`Pop`、`PopWithTransition` 默认调用 `Actions.Reset()` 清理瞬态边沿与按住状态而不丢失绑定、轴和指针锁定（设置 `Manager.KeepInputOnSwitch = true` 可在切换时保留按住状态）。
- **共享音频**：Manager 不需要自己的混音器。建在 Manager 作用域（或其祖先作用域）上的 `sound.Mixer` 不会随场景退出而销毁，因此背景音乐与音效组在每次 2D ↔ 3D 切换期间持续播放，各场景通过自身闭包访问该混音器。建在场景 `Enter` 作用域下的混音器会随该场景一起停止。
- **2D 叠加层与按需重绘**：在 3D 场景上 `Push` 一个 `Transparent: true` 的 2D 控制器会保持下方 3D 画面可见，同时暂停其 `Update` 并将被暂停层的指针事件设为 `PointerEventsNone`。配置 `HostOptions.Viewport` 时，透明压入的 2D 叠加层会将零值 `BarColor` 视为 `core.Transparent` 以免黑边遮挡 3D 视图。调用 `mgr.Invalidate()` 可按需重绘已挂载的 2D 画布，而不会重建 3D 视图。
- **无障碍**：过渡画布对辅助技术隐藏。2D 场景绘制所用的画布是没有标签的图像，axe 等审计工具会报告它们；游戏已由其他视图描述时，设置 `HostOptions.CanvasElementsHidden` 将它们一并隐藏（Web 上为 `aria-hidden`），`HostOptions.Children` 与 `Controller.View` 场景的视图仍对辅助技术可见。

如需查看完整的可运行示例（通过 `Manager.View` 在 2D 庭院大地图与 3D glTF 神龛之间淡入淡出切换、在 3D 视图上压入透明 2D 暂停叠层，并跨切换共享同一个 `*input.Actions` 与 `*sound.Mixer`），请参阅 [`examples/lantern3d`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/lantern3d)。

## 无窗口渲染场景文件

`SceneDoc.Has3D()` 判断场景是否需要走 3D 路径：版本 4 及以上、带有 `environment`，或任一对象设置了相机、灯光、网格、模型、网格地图、地形、CSG 形状、3D 路径、`posZ`、旋转或 `scaleZ` 的场景。`sceneformat` 的虚拟相机导演也用它判断，因此调用它的工具会随新增的 3D 字段保持一致。

`sceneformat.RenderBuilt(built, width, height)` 在没有窗口和 GPU 的情况下把已构建的 2D 场景渲染为 `*image.RGBA`，与商店截图的做法相同：带虚拟尺寸的场景按比例缩放以适应尺寸并居中，在其 `backgroundColor`（未设置时为 `#10141f`）上加黑边，再由 [`softraster`](softraster.md) 光栅化；`softraster` 既不链接 `testing`，也不链接 MCP 服务器。

```go
src, err := os.ReadFile("scenes/title.scene.yaml")
if err != nil {
	return err
}
doc, err := sceneformat.Parse(src)
if err != nil || doc.Has3D() {
	return err // 3D 场景通过 scenemodel 渲染
}
built, err := sceneformat.Build(doc, assets)
if err != nil {
	return err
}
img, err := sceneformat.RenderBuilt(built, 1280, 720)
```

## 场景文件中的物理

使用 [`game/sceneformat`](editor.md#内置物理组件817) 编写的 YAML 场景可以直接在对象上声明 2D（`body2d`、`collider2d`、`trigger2d`、`joint2d`）和 3D（`body3d`、`collider3d`、`trigger3d`、`joint3d`）物理组件，并复用 [`game.yaml`](project.md) 中的具名碰撞层。将构建好的场景传给 `sceneformat.BuildPhysics`，即可实例化对应的 `physics.World`、`physics.RigidWorld` 与 `physics3d.World` 并在每个固定时间步与场景一起推进。

## 场景文件中的 2D 光照

YAML 场景还可以设置 `ambientColor`、`lighting2d` 配置块（`mode`、`bufferScale`、`lightComposite`），并在对象上附加内置的 `light2d`（支持可选 `textureOffsetX`/`textureOffsetY` 与图层/Z 范围边界）和 `occluder2d`（矩形、多边形、开放折线或瓦片地图碰撞，支持 `cullMode` 与 `closed`）组件。`sceneformat.Build` 会自动构建 `BuiltScene.Lights2D`（`*lights2d.Scene`），使 `BuiltScene.Draw` 在游戏与编辑器的光照预览中渲染出完全一致的 2D 光照与阴影（[`game/editor`](editor.md#内置-2d-光照与遮挡体组件887)）。对于用 Go 构建的 `scene.Scene`，`Scene.DrawLitRange` 会按图层顺序与可选升序 Z 切片分区绘制，使逐光源深度范围精准生效。

## 场景文件中的 2D 导航区域

YAML 场景可以在对象上直接声明可行走或障碍物 `navregion2d` 多边形，并可选扣除瓦片地图的实心碰撞几何（`subtractTileCollision: true`）。`sceneformat.Build` 会通过 [`game/pathfind/navbake`](navbake.md) 将其烘焙为 `BuiltScene.NavBake2D`（`*navbake.Mesh`）与 `BuiltScene.NavMesh2D`（`*pathfind.NavMesh`），从而使编辑器的 2D 导航网格叠加层和 **Test Path** 工具得到与游戏完全一致的寻路结果（[`game/editor`](editor.md#内置-2d-导航区域组件888)）。

## 场景文件中的粒子效果

对象的 `particles` 块恰好指定 `file`（版本化的粒子发射器文件）与 `effect`（版本化的[粒子效果文件](particles.md#效果文件)，用各自的延迟、时长和画质等级一起播放多个发射器）之一。可选的 `atlas` 解析每个发射器的帧名，`params` 按对象设置效果声明的参数：

```yaml
objects:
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

`sceneformat.Build` 和 `BuiltScene.Instantiate` 在 `BuiltObject.Effect` 上构建活动的 `particles.EffectPlayer`，按名称顺序应用参数，并在对象的世界位置启动；`BuiltScene.Update` 步进它，`BuiltScene.Draw` 通过 `EffectPlayer.Tint` 按 Z 顺序绘制它，对象与图层的 modulate 和透明度会像作用于单个发射器那样淡化其粒子与拖尾，`BuiltObject.Sync` 跟随移动或调整了 modulate 的对象。2D 发射器文件的 `x`、`y` 和 `rotation` 是对象坐标系中的偏移，无论对象直接引用该文件还是通过效果引用。`BuiltScene.SetParticleQuality` 把游戏当前的画质等级传给每个已构建的播放器（包括之后实例化的），由每个发射器的 `minQuality` 决定是否播放。场景设置了效果未声明的参数、缺失的以文件引用的发射器，以及图集缺少帧，都会被 `game check` 报告。

## 场景文件中的声音发射器与声音区域

2D 与 3D YAML 场景中的对象可以通过内置的 `sound` 组件（`sceneformat.RegisterSoundComponent`）或 `sound` 字段放置环境或移动声源，也可以通过 `soundZone` 定义空间音频总线区域：

```yaml
layers:
  - name: world
    objects:
      - id: waterfall
        x: 120
        y: 40
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            near: 20
            far: 300
            farCutoffHz: 800
            doppler: true
      - id: cave
        x: 500
        y: 0
        soundZone:
          bus: cave
          fade: 0.5
          reverbSend: 0.8
          radius: 120
```

- **2D 运行时**：在传给 `sceneformat.Build` 的解析器上实现 `sceneformat.SoundResolver`（例如 `sceneformat.SoundMap`），或在构建后调用 `BuiltScene.BindSounds`。`BuiltScene.SoundEmitters` 保存实时 `*sceneformat.SoundEmitter2D` 句柄（自动传播 `.sound.yaml` 与 `SoundEmitterDoc` / `components.sound` 的定向声锥、对象旋转方向、`rolloff`、`rolloffFactor`、`panWidth` 与 `panningStrength`），`BuiltScene.SoundZones` 保存 `*sound.ZoneRouter`。每帧调用 `BuiltScene.UpdateSounds(listener, dt)`（或设置 `BuiltScene.SoundMixer` 后调用 `BuiltScene.Update(dt)`）。
- **声明式 `audio_listener2d` 与听者速度追踪**：在玩家或目标对象上挂载内置 `audio_listener2d` 组件（`sceneformat.RegisterAudioListener2DComponent`，支持 `current`、`near`、`far`、`rolloff`、`rolloffFactor`、`panWidth`、`panningStrength`、`dopplerScale`、`speedOfSound`）以替代默认摄像机听者，运行时可通过 `BuiltScene.SetCurrentAudioListener2D` 切换。若无 `current: true` 的监听组件，`BuiltScene.Update` 自动回退到 `BuiltScene.Camera`，并为两种听者自动计算帧间 `Listener2D.Velocity`（在首帧或切换听者时抑制跳变尖峰），从而触发准确的 2D 多普勒音高变化。
- **2D 遮挡与低通闷音**：将 `BuiltScene.SoundOcclusion2D` 设为自定义回调，或直接使用 `sceneformat.PhysicsSoundOcclusion2D(world, cfg)`（基于 `physics.World.RaycastLayer`）与 `sceneformat.Lights2DSoundOcclusion2D(built.Lights2D, cfg)`（基于内置 `occluder2d` 组件），即可对被遮挡的 2D 声源实时施加音量衰减与低通滤波（除非发射器设置了 `disableOcclusion: true`）。
- **3D 运行时**：在 `sceneformat.BuildNodes3D` 之后调用 `sceneformat.BuildSoundEmitters3D(doc, nodes, resolver)` 构建 `*sceneformat.SoundScene3D`，并将每个 `*sceneformat.SoundEmitter3D` 以 `scene3d.AttachmentSoundEmitter` 键挂载到对应 `*scene3d.Node` 上（区域以 `scene3d.AttachmentSoundZone` 挂载）。调用 `SoundScene3D.Update(listener3D, dt)` 即可同步移动的 3D 节点、实时声像、多普勒速度、距离低通与 3D 声音区域。
- **默认总线与发送**：听者在所有区域之外时，只有场景顶层的 `soundZoneDefaultBus` 保持满权重，各区域的 `bus` 都会淡出至静音。区域与游戏音效共用同一总线时（例如为房间混响使用 `effects`），把 `soundZoneDefaultBus` 设为该总线，音效在区域外即以干声播放，只有区域的 `reverbSend` 随进出淡入淡出。`reverbSend` 与 `sendBus` 只在软件混音中生效：`sound.SoftwareMixer`（`BuiltScene.SoundSoftware`、`SoundScene3D.Software`），或调用 `EnableSoftwareOutput` 之后的 `sound.Mixer`。
- **距离剔除与钳制（`farMode`）**：`farMode: cull`（默认）下，超出 `far` 距离的发射器会停止播放并释放全部发声槽（零活跃发声），待听者回到范围内时自动重启循环播放；设为 `farMode: clamp` 时，超出 `far` 的发射器保持播放并维持在 `far` 处达到的衰减音量。
- **校验与重命名**：`go tool game check`（`assetcheck`）会校验每个发射器的 `sound` 路径存在并解析 `.sound.yaml` 资源，按精确文件与行号报错；移动音频文件时 `refs.PlanMove` 会自动重写场景中的发射器路径。

## 场景文件中的在屏通知器

对象的内置 `on_screen` 组件会以相机视野为参照，监视对象局部空间中的一个矩形，并在它进入或离开画面时发出通知：

```yaml
objects:
  - id: torch
    x: 100
    y: 50
    particles: {file: fx/fire.particles.yaml, atlas: fx}
    components:
      on_screen:
        x: -16          # 被监视的局部空间矩形（默认为原点处的 16x16）
        y: -16
        width: 32
        height: 32
        margin: 32      # 迟滞带：离开视野超过该距离后才发出 exited
        subtree: true   # 可选：同时暂停并恢复所有后代上的匹配目标
        pause: [particles]   # 离屏时暂停的部分：particles、skeleton、behaviors、controllers、path_follow、sound、physics
connections:
  - {from: torch, event: on_screen.entered, to: hud, handler: show_torch}
  - {from: torch, event: on_screen.exited, to: hud, handler: hide_torch}
```

`sceneformat.Build` 会把通知器收集到 `BuiltScene.Notifiers`，`BuiltScene.Update` 以场景自身的相机视野（虚拟视口经过 `BuiltScene.Camera`）为参照逐个步进：矩形开始与某个视野重叠时发出 `entered`（或第一次更新时已在视野内），离开所有视野（含 `margin` 迟滞带）时发出 `exited`。旋转或缩放后的对象矩形用包含其角点的轴对齐矩形覆盖，旋转或缩放的相机可视范围也按同样方式计算，因此判定始终是廉价的矩形相交。事件经由场景的 `connections` 分发：把 `Connect` 返回的 `Signals` 赋给 `BuiltScene.ScreenSignals`，通知器状态翻转时就会运行连接的处理器。只要任一视野能看到对象就算在屏，因此分屏游戏把每个视口的相机传给 `BuiltScene.UpdateWithViews(dt, views...)`。`pause` 列出的部分（`particles`、`skeleton`、`behaviors`、`controllers`、`path_follow`、`sound`、`physics`）在离屏期间暂停，并在回到画面或持有通知器被释放时无损恢复；设置 `subtree: true` 可同时控制当前对象及全部后代，并在嵌套通知器重叠时避免重复暂停。

不使用场景文件的游戏可以用 `scene.ScreenNotifier` 获得同样的行为：一个带有世界坐标 `Rect`、`Margin` 以及 `OnEnter`、`OnExit` 回调的 Go 值，每次更新调用一次 `Step(views ...*tilemap.Camera)`。

## 场景文件中的运动行为组件

YAML 场景中的对象可以附加十种内置 2D 运动行为组件——每种均带有 `version: 1` 字段及可选的 `enabled: true` 开关——并通过 `BuiltScene.Step(dt)`（多相机 `"view"` 边界时使用 `BuiltScene.StepWithViews(dt, views...)`）在固定步长循环上确定性推进：

```yaml
components:
  bullet: {version: 1, speed: 240, acceleration: 0, gravity: 0, angle: 90, setAngle: true, bounceOffSolids: false}
  sine: {version: 1, property: y, period: 1.5, magnitude: 6, wave: sine, phase: 0}
  rotate: {version: 1, speed: 180, acceleration: 0}
  orbit: {version: 1, target: "", radius: 32, speed: 90}
  move_to: {version: 1, maxSpeed: 120, acceleration: 0, stopOnSolids: false}
  wrap: {version: 1, mode: scene}
  bound: {version: 1, mode: edge}
  destroy_outside: {version: 1, margin: 64}
  fade: {version: 1, fadeIn: 0, wait: 1, fadeOut: 0.5, destroy: true}
  flash: {version: 1, on: 0.05, off: 0.05}
```

- **注册与 Schema**：使用 `sceneformat.RegisterBehaviorComponents(reg)`（或 `sceneformat.BehaviorComponentRegistry()`）将这十种组件注册到 `*sceneformat.ComponentRegistry`。它们默认内置于编辑器检查器、编辑器内试玩（Play-in-Editor）以及已发布的场景 JSON Schema 中。
- **物理实心体与释放**：在调用 `sceneformat.BuildPhysics` 构建 `PhysicsScene`（自动挂到 `BuiltScene.Physics`）后，`bullet.bounceOffSolids` 和 `move_to.stopOnSolids` 会自动检测场景的 2D 物理碰撞体和瓦片地图的实心瓦片标志。`destroy_outside` 与启用 `destroy: true` 的 `fade` 通过 `BuiltScene.Free(id)` 移除对象及其子节点（使用 `SpawnConnected` 时同步销毁对应的 ECS 实体）。
- **事件与处理函数**：将 `Connect(doc, reg, built)` 返回的 `*sceneformat.Signals` 赋给 `BuiltScene.Signals`，即可在 YAML 场景中直接把 `bullet.bounced`、`move_to.arrived`、`wrap.wrapped`、`destroy_outside.destroyed`、`fade.finished` 和 `flash.finished` 连接到处理函数（`setSpeed`、`setAngle`、`start`、`stop`、`moveTo`、`flash`），无需编写胶水 Go 代码。
- **Go 辅助包**：不使用场景文件的游戏可直接导入 `github.com/nsgo-dev/nsgo-game/pkg/motion`（`motion.Bullet`、`motion.Sine`、`motion.Rotate`、`motion.Orbit`、`motion.MoveTo`、`motion.Wrap`、`motion.Bound`、`motion.DestroyOutside`、`motion.Fade` 与 `motion.Flash`），复用同一套步率无关的 `detmath` 确定性数学实现。

## 逐对象变换限制

2D 或 3D YAML 场景中的任意对象（以及 `ObjectOverride`）都可以声明可选的 `limits` 映射，将自身的局部变换属性钳制在 `[min, max]` 范围内：

```yaml
objects:
  - id: door
    rotY: 0
    limits:
      x: {min: -2, max: 2}
      rotY: {min: 0, max: 1.92}
      scaleX: {min: 0.5}
```

- **支持的键**：`x`、`y`、`posZ`、`rotation`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY` 与 `scaleZ`。每项接受可选的 `min` 和 `max` 数值；省略任一端表示该侧不设上限或下限，在 `overrides` 中写 `{}` 可清除从基础场景继承的该属性限制。未知键、非有限数值（`NaN`/`Inf`）以及 `min > max` 都会被 `sceneformat.Parse`、`sceneformat.Validate` 与 `game check` 拒绝，并在错误中指出具体字段路径。
- **单位与坐标空间**：边界与对象自身变换字段使用相同的单位和空间——父对象的局部坐标空间（顶层对象为所在图层空间），旋转属性（`rotation`、`rotX`、`rotY`、`rotZ`）使用弧度。
- **构建与运行时执行**：`sceneformat.Build`、`BuiltObject.Sync`、`sceneformat.BuildNodes3D` 与 `scenemodel.Build` 会按 `limits` 钳制编写的初始变换，同时不修改源 `SceneDoc`。在时间轴过场动画中，`cutscene.TimelinePlayer` 会在每次 `Update` 与 `Seek` 中，在全部姿态轨道之后（3D 为 actor、animation、activation、`driver`、`parent`、`copy`、`aim`、`ik`、`splineik` 与 `spring` 轨道；2D 为 actor、animation、activation 与 `driver` 轨道）、相机轨道之前统一执行 `limits`（详见[过场动画](cutscene.md#逐对象变换限制)）。
- **与 2D `bound` 行为组件的区别**：内置的 `bound` 运动行为组件只在 `BuiltScene.Step` 玩法步进期间把 2D 对象的位置限制在场景或相机视野矩形内；而 `limits` 是声明式的逐对象范围约束，覆盖 2D 与 3D 中的位置、旋转与缩放，在场景构建与过场动画摆放后生效。

## 将场景组件生成到 ECS

`sceneformat.ComponentType` 可以声明可选的 `Spawn func(w *entities.World, e entities.Entity, fields map[string]any) error` 工厂函数，将 YAML 组件转换为 `game/entities` 中的强类型 ECS 组件状态（[实体](entities.md#从-yaml-场景生成实体)）。将组件注册表传入 `sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{Components: reg})`（或传入 `sceneformat.SpawnConnected`，它会自动转发注册表）即可启用。在生成第一个实体之前，所有组件都会先按注册表校验并填充默认值；随后实体按深度优先的文档顺序生成，同一对象上的组件按组件名升序执行 `Spawn`。若任一 `Spawn` 返回错误，已生成的实体会全部销毁回滚，并返回包含图层名、对象 ID 与组件名的错误。`SpawnEntities(doc, world)` 仍等价于 `SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{})`。

每个已注册的 `sceneformat.Field`（及处理器参数）还可以声明仅用于界面展示的 `Editor` 提示（`"name"` 或 `"name:arg"`，例如 `"multiline"`、`"color"`、`"angle"`、`"asset:.png,.atlas.yaml"`、`"object"` 或插件绘制器 `"health.bar"`）。`ComponentRegistry.Register` 会拒绝其中的空白字符、控制字符以及 `:` 前为空的绘制器名称，同时保持磁盘上的 YAML 值、运行时校验、`Spawn` 与生成的 JSON Schema 完全不变（[编辑器](editor.md#组件类型)）。

## 运行时场景实例化

`BuiltScene.Instantiate(doc, resolver, opts)` 可在运行时把保存好的 YAML 场景文件实例化到正在运行的 `BuiltScene` 的 `opts.Layer` 图层下（可选挂到父对象 `opts.Parent` 下，局部位置为 `(opts.X, opts.Y)`），`BuiltScene.Free(id)` 则可随时移除该对象及其全部子节点：

- **ID 前缀与文档同步**：`Instantiate` 创建 ID 为 `opts.Prefix` 的根对象（若 `opts.Prefix` 为空，则按 `opts.Source` 文件名、`doc.Name` 或 `"instance"` 派生场景内唯一的 `<base>#<n>`），并把所有被实例化对象与连接加上 `<prefix>/<id>` 前缀，与静态 `ObjectDoc.Scene` 解析保持一致。同时把对象和带前缀的连接追加到 `BuiltScene.Doc`，让 `Encode`、MCP 场景检查与编辑器远程场景树保持同步，并在底层切片扩容或移动时重新绑定 `*ObjectDoc` 指针。
- **校验、防循环与原子性**：在修改场景前先完成文档校验与解析（拒绝瓦片地图、静态或运行时递归循环引用、超过 `MaxSceneNesting` 层的嵌套、资源缺失、ID 冲突，以及 `ComponentType.Spawn` 或连接校验失败）；出错时场景、实体世界与信号表均保持原状。
- **接入全部运行时系统**：运行时生成的对象接入与静态构建相同的系统——精灵按精确 Z 序插入 `BuiltLayer.Batches`（跨图集时自动拆分批次），`tiling_sprite` 与 `nineslice` 组件按 Z 序加入 `BuiltLayer.TilingSprites` 与 `BuiltLayer.NineSlices`（见 [sprite](sprite.md#场景组件tiling_sprite-与-nineslice)），粒子发射器与骨骼加入图层更新，对象 `groups` 加入 `BuiltScene.InGroup`（`BuiltObject.Find` 亦支持跨实例化前缀解析 `"body/sprite"` 等相对子路径），2D/3D 刚体、碰撞体与触发器注册到 `BuiltScene.Physics`，`light2d` 与 `occluder2d` 注册到 `BuiltScene.Lights2D`，`navregion2d` 与 `nav_link` 更新 `BuiltScene.NavBake2D` 与 `BuiltScene.NavMesh2D`，`on_screen` 通知器与运动行为加入 `Update`/`Step`，可选 `opts.World` 会在 `opts.Parent` 实体下建立父子层级并附加 `entities.Groups` 与执行 `ComponentType.Spawn`，可选 `opts.Signals` 通过 `Signals.Add` 原地挂载连接并保留其余对象的待派发事件与一次性连接状态。
- **完整与延迟释放**：`BuiltScene.Free(id)` 在同一步内把对象及其子节点从上述所有系统卸载（调用 `Signals.Remove` 并自底向上销毁 ECS 实体），重复调用幂等返回 `false`。在 `BuiltScene.Update`、`BuiltScene.Step` 或 `PhysicsScene.Step` 期间调用 `Free` 会立即标记待释放并延后到步末执行结构清理；在这些循环之外也可使用 `QueueFree` 与 `FlushFree` 显式延迟释放。
- **零分配实例池**：对于高频生成场景（例如每秒生成并销毁 1000 个以上的子弹或敌人），`BuiltScene.NewInstancePool(doc, resolver, opts)` 会预先编译预制体模板（`Prewarm`、`Spawn(x, y)`、`Free(inst)`），预热后稳态生成与销毁（含精灵、2D 物理、2D 光照、ECS 实体与内部信号连接）每步零堆分配。

## 将大型场景划分为流式网格单元与数据层

大型开放区域关卡可以继续作为单一 YAML 源文件编辑，在运行时按空间单元流式加载，并动态开关剧情或环境数据层：

```yaml
partition:
  cellSize: 256
  loadRadius: 1
  unloadRadius: 2
  maxObjectsPerCell: 64
  grids:
    - name: far
      cellSize: 1024
      loadRadius: 2
      unloadRadius: 3
dataLayers:
  - name: quest_act2
    state: unloaded
  - name: night_props
    state: active
    parent: quest_act2
  - name: editor_notes
    editorOnly: true
layers:
  - name: world
    objects:
      - id: player_spawn
        x: 120
        y: 120
        alwaysLoaded: true
      - id: long_bridge
        x: 512
        y: 256
        grid: far
      - id: lantern_1
        x: 180
        y: 140
        dataLayers: [night_props]
```

- **模式校验与按边界分格**：`partition:` 定义正方形网格单元（要求 `cellSize > 0`、`unloadRadius >= loadRadius > 0`，可选 `plane: xy | xz`，默认 `xy`；可选更粗粒度的额外 `grids` 与 `maxObjectsPerCell` 预算）。分区按顶层对象及其全部子节点的合并世界边界归格（子节点始终跟随父节点所在单元）：若对象尺寸大于所在网格的 `cellSize`，会自动提升到能容纳它的最细更粗网格，若大于所有网格则提升为 `alwaysLoaded`。在 `xz` 平面上，`model:` 对象的边界取其模型几何体，`game partition`、`game release` 与 `game check` 会从项目中加载模型（运行时调用 `PartitionScene` 需通过 `PartitionOptions.Resolver` 加载，未提供时按对象原点归格）。`editorOnly: true` 数据层（及其子层）会在构建输出中完全剔除。
- **确定性构建输出**：`go tool game partition <scene.yaml>`（`go tool game release` 也会为声明了 `partition:` 的场景自动执行）调用 `sceneformat.PartitionScene`，把确定性的单元场景片段与 `partition.manifest.yaml` 写入 `.game/partition/<scene>`（属于构建产物，不提交到仓库）。`game release` 不会把该目录复制进发布的游戏：从文件流式加载的游戏需要把片段写到构建会嵌入的位置（`go tool game partition -out assets/partition/world scenes/world.scene.yaml`，再设置 `StreamerConfig.FS` 与 `ManifestPath`），或在运行时调用 `sceneformat.PartitionScene` 并把结果传给 `StreamerConfig.Result`。`go tool game check` 会按精确的文件与行号报告引用未声明数据层的对象、超出 `maxObjectsPerCell` 预算的单元，以及目标未标记 `alwaysLoaded` 的跨单元 `connections`。
- **运行时 `sceneformat.Streamer`**：围绕任意数量的 `sceneformat.StreamingSource`（`X`、`Y`、`Z`、`RadiusScale`、`Priority`、`Wait`）流式加载单元，复用 `world3d.ChunkStreamer` 在后台线程读取（同时支持 2D `xy` 与 3D `xz`）。加载顺序严格确定：先按来源 `Priority`（高优先），再按到最近覆盖来源的距离，最后按网格名与单元坐标。卸载采用 `unloadRadius >= loadRadius` 滞后半径，防止边界来回抖动。`MaxReadsPerFrame` 与 `MaxInstancesPerFrame` 分别限制每帧后台读取与主线程实例化预算；大型单元可跨多帧分批准备并在完成后原子出现。当 `Wait: true` 来源所在单元仍在加载时，`Streamer.Waiting()` 与 `Streamer.PendingWaitCells()` 会上报状态，供游戏暂停角色移动以免掉落。读取或实例化失败的单元通过 `OnError` 以 `*sceneformat.CellError` 上报，其中给出该单元的片段文件，其 `FieldError` 路径指向该片段，不会让 `Waiting()` 一直为真；读取失败会在下一次 `Update` 重试，实例化失败则在该单元卸载并重新加载后重试。目标未加载的跨单元连接在运行时会安全跳过并通过 `OnWarning` 输出警告。在大型 3D 世界中，可通过 `StreamerConfig.FloatingOrigin`（或 `SetFloatingOrigin`）绑定共享的 `*world3d.FloatingOrigin` 并在原点重置时调用 `Streamer.ShiftOrigin(delta)`，使新提交与已加载的单元根节点始终与局部渲染坐标保持一致，而存档快照保持规范的世界坐标。
- **运行时数据层与状态持久化**：`BuiltScene.SetDataLayer(name, state)` 可在 `unloaded`（未实例化）、`loaded`（已实例化在 `BuiltScene.Objects` 中但 `BuiltObject.Active() == false`，不模拟也不绘制）与 `active`（活跃运行）之间切换。数据层的生效状态取自身与父层状态中的较低者，对象仅在其所在单元与所有所属数据层均允许时存在。运行时变更的状态（移动后的位置、已打开的宝箱等组件字段、开关或已销毁标记）会按稳定对象 ID 保留，在单元卸载重加载后自动恢复，并通过 `Streamer.Snapshot`、`Streamer.Restore`、`EncodeStreamStateYAML` 与 `EncodeStreamStateJSON` 以纯文本 YAML 或 JSON 存档。完整 2D 示例见 `examples/streamworld`。
- **多文件世界图层 / 子关卡**：在 `dataLayers` 条目中设置可选的 `file:`（如 `levels/level_lighting.layer.yaml` 或 `levels/level_geo.scene.yaml`），即可在共享世界坐标下组合对等的子关卡文件且不加 ID 前缀。`sceneformat.Resolve` 会合并其图层、对象（自动归属到对应数据层）与连接，并拒绝循环引用和跨子关卡重复 ID；`BuiltScene.SetDataLayer`、`scenemodel.Built.SetDataLayer` 与 `Streamer.SetDataLayer` 支持运行时加载、暂停与卸载；`PartitionScene` 会剔除 `editorOnly` 子关卡；编辑器的“世界图层”面板在保存时仅写入修改过的子关卡文件，未改动的子关卡与持久化根场景文件保持逐字节不变。

## 输入行为组件

YAML 场景中的对象可以附加八种内置的输入驱动控制器组件——每种均带有 `version: 1` 字段及可选的 `enabled: true` 开关——并与十种运动行为一起通过 `BuiltScene.Step(dt)` 在固定步长循环上确定性步进：

```yaml
components:
  platform: {version: 1, config: data/player.platformer.yaml, left: move_left, right: move_right, jump: jump}
  eight_direction: {version: 1, maxSpeed: 120, acceleration: 800, deceleration: 1000, directions: 8, setAngle: false, axis: move}
  tile_movement: {version: 1, tileSize: 16, speed: 8, axis: move, tilemapLayer: ground}
  car: {version: 1, maxSpeed: 200, acceleration: 300, steerSpeed: 180, drift: 0.2, axis: move}
  drag_drop: {version: 1, axes: both}
  turret: {version: 1, range: 160, rotateSpeed: 180, fireRate: 2, targets: [enemies]}
  line_of_sight: {version: 1, range: 200, coneOfView: 90, obstacles: solids, targets: [players]}
  path_agent: {version: 1, maxSpeed: 80, radius: 6, avoidanceEnabled: true, rotateObject: true}
```

- **注册与 Schema**：使用 `sceneformat.RegisterInputBehaviorComponents(reg)`（或 `sceneformat.InputBehaviorComponentRegistry()`）将全部八种组件注册到 `*sceneformat.ComponentRegistry`（`sceneformat.InputBehaviorComponent(name)` 与 `sceneformat.InputBehaviorComponentNames()` 可逐个查询）。它们默认内置于编辑器检查器、编辑器内试玩（Play-in-Editor）以及已发布的场景 JSON Schema 中。
- **输入与指针接入**：把 `*input.Actions`、`*replay.Player`、`*replay.Recorder` 或任意 `sceneformat.ActionInput` 赋给 `BuiltScene.Input`（Play-in-Editor 会自动接入当前活动输入）。`axis` 依次读取命名 2D 向量（`VectorInput`）、`<axis>_x`/`<axis>_y` 轴或 `<axis>_left`/`_right`/`_up`/`_down` 动作。对于 `drag_drop`，直接更新 `BuiltScene.Pointer` 或调用 `BuiltScene.SetPointer(x, y, pressed)`。
- **物理、瓦片地图、分组与导航网格**：`platform` 包装 `platformer.Controller` 与 `BuildPhysics` 在 `PhysicsScene.CharacterBodies2D` 中创建的 `physics.CharacterBody`（可通过 `PlatformerConfigResolver` 或 `FileResolver` 加载 `.platformer.yaml`），与直接调用 `platformer.Controller` 逐帧一致；`tile_movement` 逐格步进并在 `tilemapLayer`（或场景中所有瓦片层）的实心瓦片前停下；`turret` 从场景 `groups`（`BuiltScene.InGroup`）选取存活目标；`line_of_sight` 使用 `ai.PhysicsLineOfSight` 按射程、视锥角和障碍物（实心体、实心瓦片或命名物理层）判断视线；`path_agent` 将 `pathfind.NavAgent` 统一注册到 `BuiltScene` 持有的 `*ai.NavCrowd`（`BuiltScene.NavCrowd2D()`）中，同时支持 `BuiltScene.NavMesh2D` 与 `BuiltScene.TiledNavMesh2D`（在动态 `nav_obstacle2d` 延迟初始化 `TiledNavMesh2D` 时自动切换，并将开启避障的 `nav_obstacle2d` 形状作为静态 ORCA 线段输入群体），支持可选的 `radius`、`maxAcceleration`、`stoppingDistance`、`arrivalRadius`、`avoidanceEnabled`、`avoidanceLayer`、`avoidanceMask`、`avoidancePriority`、`stationary`、`includeFlags`、`excludeFlags`、`areaCosts` 与 `areaEnterCosts`。在 3D 场景中则改为在 `BuiltScene.NavMesh3D`（用 `navbake3d.LoadFS` 读取场景 `navMesh` 文件后设置，并用它的 `File.NavFilter` 设置 `BuiltScene.NavFilter3D`，代理就会遵循文件中的区域代价与排除区域，代理自己的 `areaCosts` 叠加在其上；避障字段在 3D 中不生效）上包装 `pathfind3d.NavAgent`，并沿 `follow` 指定的 `path3d` 巡逻一次，或配合 `loop: true` 循环巡逻。
- **事件与处理函数**：设置 `BuiltScene.Signals` 后即可在场景连接中把 `platform.jumped`、`platform.landed`、`tile_movement.arrived`、`drag_drop.picked`、`drag_drop.dropped`、`turret.shoot`、`line_of_sight.seen`、`line_of_sight.lost`、`path_agent.arrived`、`path_agent.unreachable`、`path_agent.link_entered`、`path_agent.waypoint` 与 `path_agent.finished` 接到处理函数（`simulateControl`、`setEnabled`、`moveTo`、`follow`、`stop`、`setAvoidance`、`setStationary`、`drop`、`clearTarget`）。
- **Go 强类型状态访问与快照/恢复**：可通过 `PlatformState`、`EightDirectionState`、`TileMovementState`、`CarState`、`DragDropState`、`TurretState`、`LineOfSightState`、`PathAgentState` 以及 `IsOnFloor`、`IsMoving`、`HasTarget` 读取实时状态，并通过 `SimulateControl`、`SetControllerEnabled`、`PathAgentMoveTo`、`PathAgentMoveTo3D`、`PathAgentFollow`、`PathAgentStop`、`PathAgentSetAvoidance`、`PathAgentSetStationary`、`DropDrag`、`ClearTurretTarget` 从 Go 代码控制。`BuiltScene.Snapshot()` 与 `BuiltScene.Restore(snap)` 将所有控制器状态（含 `platformer.Controller` 内部计时器）以纯文本 YAML/JSON 可序列化结构（`ControllerSnapshot`，版本 1）原子化保存与恢复。

### 输入驱动的移动

不使用 `BuiltScene.Step` 的 Go 运行时代码也可以继续直接调用 `StepEightDirection`（配合 `EightDirectionState` 与 `EightDirectionConfig`），以相同的四向或八向定量化、加速与减速规则在固定步长中推进移动。

## 场景文件中的自动包络蒙皮

版本 4 的 YAML 场景支持在声明了 `mesh`、`model`（可选配合 `modelMesh` 或 `modelNode`）或根级 `csg` 基本体/组合器的 3D 对象上配置可选的 `skin` 块：

```yaml
- id: hip
  "y": 1
  children:
    - id: knee
      "y": -0.38
      children:
        - id: ankle
          "y": -0.38
- id: leg
  "y": 0.62
  scaleX: 0.08
  scaleY: 0.4
  scaleZ: 0.08
  mesh: capsule
  skin:
    joints: [hip, knee, ankle]
    radius: 0.12
    subdivisions: 16
```

- **字段**：`joints` 按骨骼链顺序列出 1 到 128 个（`sceneformat.MaxSkinJoints`）不重复的场景对象 ID；可选 `radius` 指定米为单位的包络衰减距离（`0` 按网格静止包围盒自动选取）；可选 `subdivisions` 沿蒙皮内置基本体的 Y 轴插入 0 到 256 个（`sceneformat.MaxSkinSubdivisions`）额外环数（`0` 对 `capsule` 和 `cylinder` 默认插入 16 个额外环）。
- **校验与实例化**：`sceneformat.Parse` / `Validate` 与 `go tool game check` 要求场景版本为 4+，禁止将 `skin` 与 `gridMap`、`terrain` 或 CSG 组合器子节点混用（同时 `scenemodel.Build` 与 `go tool game check` 会拒绝已包含 glTF 蒙皮的 `model`、`modelMesh` 或 `modelNode`），拒绝空、重复、未知、自身或后代关节 ID 以及负数/非有限参数，并返回带精确字段路径的 `*sceneformat.FieldError`。通过 `scene:` 实例化包含蒙皮骨骼的场景时，`sceneformat.Resolve` 会自动为该实例内的关节 ID 加上实例前缀。
- **运行时变形**：`scenemodel.Build` 将蒙皮对象的静止变换烘焙到世界空间，计算确定性的骨骼线段包络权重与逆绑定矩阵并存入 `Built.Skins`，`scenemodel.Renderer` 在每次 `Prepare` / `PrepareScene` 时同步更新变形网格、阴影、剔除包围盒与拾取包围盒——详见 [`scenemodel`](scenemodel.md#自动包络蒙皮)。

## 场景文件中的渲染设置

YAML 场景文件支持可选的顶层 `render` 块（`SceneDoc.Render`、`*sceneformat.RenderDoc`），用于保存无头渲染器与 DCC 导入使用的默认输出设置：

```yaml
render:
  resolution: [1920, 1080]
  pixelAspect: 2
  fps: 24
  frameRange: [1, 250]
```

- **字段**：`resolution` 为正整数像素尺寸 `[width, height]`；`pixelAspect` 为有限正数的像素宽高比（省略时默认为 `1`，即方形像素）；`fps` 为有限正数的帧率；`frameRange` 为可选的闭区间帧范围 `[start, end]`（要求 `start <= end`）。解析器拒绝未知字段；`Clone` 深拷贝 `render`，`Resolve` 从基类场景继承 `render` 并在子类覆盖时替换整块，三方 `Merge` 则逐字段合并。
- **无头渲染默认值**：未显式覆盖 `Width`/`Height`、`PixelAspect` 或 `-size` 时，`scenemodel.RenderImage`、`scenemodel.NewImageRenderer` 与 `go tool game render` 默认采用场景的 `render.resolution` 与 `render.pixelAspect`（显示纵横比 `EffectiveAspect = width * pixelAspect / height`）。

## 场景文件中的默认 glTF 动画

带有 `model` 的 3D 对象支持内置 `gltfAnimation` 组件（`sceneformat.GLTFAnimationComponentName`），用于指定一个或多个在构建场景时立即求值并在播放模式下自动推进的 glTF 动画片段：

```yaml
- id: hero
  model: models/hero.glb
  components:
    gltfAnimation:
      clip: [Idle, FaceBlink]
      loop: true
      speed: 1
      autoPlay: true
      startTime: 0
```

- **字段**：`clip`（在场景对象上必填）接受单个片段名（`Idle`）或非空且不重复的片段名列表（`[Idle, FaceBlink]`）并同时播放；`loop` 控制片段到达末尾时是否循环（默认 `true`）；`speed` 为 `float32` 范围内的有限播放倍率（默认 `1`，负值反向播放）；`autoPlay` 控制进入播放模式时是否自动推进（默认 `true`）；`startTime` 指定构建时求值的初始片段时间（单位秒，`>= 0`，默认 `0`；在 `loop: false` 且 `speed < 0` 时省略则从各片段末尾开始倒放）。解析器拒绝未知字段、空值/空列表/重复片段名、非有限或越界数值以及负数 `startTime`。
- **求值与校验**：`scenemodel.Build` 校验每个片段名是否存在于已加载的 glTF 模型中（找不到时报错并列出模型可用的片段名），在构建时即按 `startTime` 将片段应用到模型的骨骼、节点变换、变形目标权重与动画指针以保证静帧渲染直接呈现初始姿态，并只写入各片段驱动的目标通道使不同目标的片段（例如骨骼片段与面部表情变形片段）互不覆盖。运行时通过 `Built.StepAnimations(dt)` 推进播放（3D 编辑器播放模式自动调用），或通过 `Built.SeekTime(t)` 确定性定位到指定时间。

## 模型逐节点光照与阴影掩码

版本 4 的 YAML 场景支持在模型对象（声明了 `model` 且未声明 `modelMesh`）上配置可选的 `nodeMasks` 映射（`ObjectDoc.NodeMasks`，`map[string]sceneformat.NodeMasksDoc`），按 glTF 节点名独立设置 32 位 3D 光照与阴影渲染图层位掩码，无需为了光照/阴影链接把带动画的模型拆分成多个场景对象：

```yaml
- id: character
  model: models/character.glb
  layers: 1
  nodeMasks:
    Head:
      lightMask: 2
      shadowMask: 4
    Hair:
      shadowMask: 8
```

- **继承规则**：`lightMask` 与 `shadowMask` 各自独立地由后代 glTF 节点继承，未设置时回退到对象的 `layers`（为 `0` 时默认为图层 1）；摄像机可见性仍遵循对象的 `layers`。
- **校验与覆盖**：要求场景版本为 4+ 且设置了 `model`（不可与 `modelMesh` 同用），拒绝未知字段、空节点名、空条目与 `0` 掩码，若键名在模型中不存在则 `scenemodel.Build` 返回 `*sceneformat.FieldError`。在 `ObjectOverride` 中 `nodeMasks` 替换整个映射，`{}` 会清空它。

## 3D 灯光的全精度线性颜色

3D 灯光（`LightDoc`）与 `environment.hemisphere`（`HemisphereDoc`）在保留手写 CSS 颜色字符串（`color` / `skyColor` / `groundColor`）的同时，支持无 8 位 sRGB 量化的全精度 `float32` 线性 RGB 颜色：

- **线性三元组字段**：`light.colorLinear: [r, g, b]`（与 `color` 互斥）、`hemisphere` 灯光上的 `light.groundColorLinear: [r, g, b]`（与 `groundColor` 互斥），以及 `environment.hemisphere.skyColorLinear` / `groundColorLinear`（分别与 `skyColor` / `groundColor` 互斥）。每个通道必须为有限非负数，且 YAML 序列长度必须为 3。
- **CSS `color(srgb-linear r g b)`**：灯光与半球光的 CSS 颜色字符串也直接将 `color(srgb-linear ...)` 解析为 `float32` 线性通道，在 `scenemodel`、`lightbake` 与 glTF `KHR_lights_punctual` 导出中保持完整精度。

## 场景级 3D 物理设置

YAML 场景文件支持可选的顶层 `physics3d` 块（`SceneDoc.Physics3D`、`*sceneformat.Physics3DDoc`），用于按关卡或导入场景覆盖 `game.yaml` 中的项目级 3D 物理默认值：

```yaml
physics3d:
  gravity: [0, -1.62, 0]
  solverIterations: 12
  substeps: 6
  fixedStep: 0.016666668
```

- **字段**：`gravity` 为有限三元向量 `[x, y, z]`（单位每平方秒，`[0, 0, 0]` 显式启用零重力）；`solverIterations` 与 `substeps` 为正整数，分别覆盖 `physics3d.World.SolverIterations` 与 `Substeps`；`fixedStep` 为有限正数秒，覆盖 `scenemodel.Physics.SeekTo` 的固定步长。解析器拒绝未知字段及非三元 `gravity` 列表；`Clone` 深拷贝 `physics3d`，`Resolve` 从基类场景继承 `physics3d` 并在子类覆盖时替换整块，三方 `Merge` 则逐字段合并。
- **优先级**：`sceneformat.BuildPhysics`、`sceneformat.BuildPhysics3D` 与 `scenemodel.BuildPhysics` 会将 `physics3d` 中已设置的字段覆盖到 `game.yaml` 的 `physics.gravity3D` / `physics.solverIterations3D`（`PhysicsSettings`）与引擎默认值之上，未设置的字段继续回退到 `game.yaml` 与引擎默认值。`sceneformat.Build` 与 `scenemodel.Build` 也会将 `physics3d.gravity` 应用到 3D 粒子发射器的世界重力（覆盖 `game.yaml`，显式设置的 `scenemodel.BuildOptions.WorldGravity3D` 仍具有最高优先级）。
