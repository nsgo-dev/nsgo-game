---
title: screen
description: 把虚拟分辨率适配到任意窗口，处理安全区、全屏和方向。
group: 核心概念
order: 19
---

`game/screen` 将固定虚拟画布映射到任意窗口尺寸与宽高比，在视图坐标与虚拟坐标间转换指针输入，支持像素风整数缩放与像素对齐，为 HUD 图层计算安全区矩形，并应用玩家的视频设置。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/screen"
```

## Viewport 与缩放模式

使用游戏的虚拟分辨率（例如 `320×180`）定义 `Viewport`，并通过 `Mode` 选择适配不同窗口宽高比的方式：

```go
vp := screen.Viewport{
	Width:    320,
	Height:   180,
	Mode:     screen.ModeFit,
	BarColor: core.RGB(0x0b0e14),
}
```

| 模式 | 行为 |
| --- | --- |
| `ModeFit` | 等比缩放使整个虚拟画布完整落入窗口并居中，多余边缘填充黑边（默认）。 |
| `ModeFill` | 等比缩放铺满整个窗口并居中，超出窗口的部分会被裁剪。 |
| `ModeStretch` | 独立拉伸 X 与 Y 轴填满窗口，无黑边也不裁剪。 |
| `ModeExpand` | 按较紧的轴等比缩放，并沿另一条轴扩展可见的 `VirtualSize`，无黑边也无裁剪。 |
| `ModeKeepWidth` | 按虚拟 `Width` 铺满窗口宽度等比缩放，并按窗口宽高比自适应可见虚拟高度，无黑边。 |
| `ModeKeepHeight` | 按虚拟 `Height` 铺满窗口高度等比缩放，并按窗口宽高比自适应可见虚拟宽度，无黑边。 |

在 `Canvas.Draw` 中用 `vp.Draw(d, size, fn)` 包裹游戏绘制：

```go
return core.Canvas{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Draw: func(d *core.Drawing, window core.Size) {
		vp.Draw(d, window, func(d *core.Drawing, virtualSize core.Size) {
			gameScene.Draw(d)
			_ = virtualSize // 除 ModeExpand、ModeKeepWidth 和 ModeKeepHeight 外始终等于 (320, 180)
		})
	},
}
```

`vp.Draw` 会自动绘制黑边（`BarColor` 为 0 时默认纯黑，设为 `core.Transparent` 可不绘制黑边）、在需要时裁剪溢出、应用平移与缩放、调用 `fn`，最后恢复 `d` 的状态。调用 `vp.Layout(window)` 可直接检查计算出的 `Rect`、`VirtualSize`、`ScaleX`、`ScaleY` 和 `Bars`。

## 像素风整数缩放与对齐

对于要求像素锐利、无抖动的像素游戏，开启 `IntegerScale` 与 `PixelSnap`：

```go
vp := screen.Viewport{
	Width:        320,
	Height:       180,
	IntegerScale: true, // 使用能放进窗口的最大 >= 1 整数倍；窗口小于 1x 时回退到浮点 Fit
	PixelSnap:    true, // 对齐视口偏移，并使 Snap/SnapPoint 取整到整数虚拟像素
}

// 当 PixelSnap 开启时，将插值后的精灵或相机坐标对齐到整数虚拟像素：
drawX, drawY := vp.Snap(lerpX, lerpY)
camPos := vp.SnapPoint(targetPos)
```

包级函数 `screen.Snap(x, y)` 与 `screen.SnapPoint(p)` 会无条件四舍五入到整数虚拟像素。

在缩放或高密度屏幕上，一个点不一定是整数个设备像素（许多笔记本和手机上是 1.25、1.5 或 2.625 个），因此整数点的缩放或偏移仍可能把虚拟像素切得不均匀。在画布绘制的地方用 `cx.Env().PixelRatio()` 设置 `PixelRatio`：

```go
return core.Canvas{
	Draw: func(d *core.Drawing, window core.Size) {
		vp.PixelRatio = cx.Env().PixelRatio() // 比例变化时重绘
		vp.Draw(d, window, drawGame)
	},
}
```

此时 `IntegerScale` 选取让每个虚拟像素覆盖整数个设备像素的最大缩放（比例 1.25、窗口 1000×600 时取 2.4 点，即 3 个设备像素，而不是 3 点，即 3.75 个），连一个设备像素都放不下时仍回退到浮点 Fit；`PixelSnap` 把偏移对齐到整数设备像素。在 `Draw` 里读取比例会在它变化时（例如窗口移到另一块显示器）重绘画布。为 0 时两者都按点计算。偏移是在 `core.Canvas` 自身的坐标里对齐的，所以只有画布本身落在设备像素上时，游戏画面才落在设备像素上：布局会把视图放在设备像素上，但移动或缩放画布的变换、动画可能让它偏离像素网格。

`IntegerScale` 优先于 `Mode`，任何模式都按整数缩放的 `ModeFit` 布局。`PixelSnap` 调整 `ModeFit`、`ModeFill` 与 `IntegerScale` 的偏移；`ModeStretch`、`ModeExpand`、`ModeKeepWidth` 与 `ModeKeepHeight` 始终从窗口原点开始。

### 固定虚拟分辨率像素网格（`StretchViewport`）

默认模式（`StretchMode: screen.StretchCanvasItems`）直接缩放父画布绘制指令，因此旋转后的精灵、斜线与矢量图形会按显示器分辨率光栅化。将 `StretchMode` 设为 `screen.StretchViewport` 后，`Viewport.Draw` 会先把游戏回调渲染到虚拟分辨率离屏画布（1:1 虚拟像素），再以最近邻采样（默认 `SetImageSmoothing(false)`；设置 `ViewportSmoothing: true` 可开启线性平滑）贴图到 `Placement.Rect`，将旋转精灵、线条与粒子严格锁定在虚拟像素网格上，同时保持 `Layout`、`ViewToGame`、`GameToView` 与 `SafeGameRect` 完全一致。

## 转换指针坐标

使用 `ViewToGame` 将 `core.PressEvent`、`core.TouchEvent` 或 `core.MouseEvent` 中的视图坐标转换为虚拟游戏坐标，使用 `GameToView` 执行反向转换：

```go
if pt, ok := vp.ViewToGame(windowSize, ev.Position); ok {
	// pt 位于虚拟画布内；落在黑边或窗口外时 ok 为 false
	handleClick(pt)
}
```

`ViewToGame` 可直接接到 [`input.Actions.MapPoint`](input.md#将视图坐标映射到虚拟画布)。

## 移动端 HUD 安全区

使用 `SafeGameRectForEnv`（或传入显式 `core.Edges` 的 `SafeGameRect`）让屏幕空间 HUD 按钮与读数避开刘海、圆角、状态栏和底部指示条：

```go
safe := vp.SafeGameRectForEnv(cx.Env())
// safe 已裁剪到可见虚拟画布内，并换算为虚拟游戏坐标
scoreX := safe.Origin.X + 8
scoreY := safe.Origin.Y + 8
```

在响应式计算或 `core.Canvas.Draw` 中调用 `SafeGameRectForEnv` / `SafeRectForEnv` 会自动订阅窗口尺寸与安全区边距的变化。若是在原生 NSGo 视图坐标中布局，请使用 `screen.SafeRect(window, insets)` 或 `screen.SafeRectForEnv(cx.Env())`。

## 手机上的屏幕方向

游戏在显示它的作用域（通常是应用的根）中调用 NSGo 的 `cx.RequestOrientation` 来声明游玩时的屏幕方向。宽的虚拟画布请求横屏，高的请求竖屏：

```go
func Root(cx *core.Scope) core.Node {
	cx.RequestOrientation(core.OrientationLandscape) // 任一横屏方向
	// ...
}
```

在 iPhone 或 Android 手机上，界面会转到所请求的方向之一，并在该作用域存续期间保持不变；作用域结束后，应用恢复系统的默认方向策略。最新的有效请求优先，因此竖屏菜单或横屏小游戏可以在各自的作用域中请求自己的方向。只用 `core.OrientationLandscapeLeft` 或 `core.OrientationLandscapeRight` 可固定为单一方向；竖屏游戏使用 `core.OrientationPortrait`（可加上 `core.OrientationPortraitUpsideDown`）。

该请求在桌面端不起作用。Android 在多窗口或大屏模式下可能忽略它；浏览器只在全屏时锁定方向，而全屏必须由一次按下进入（`desktop.ToggleFullScreen(cx)`），被拒绝时会输出到浏览器控制台。在 `nsgotest` 中，`App.Orientation` 记录当前的请求。[Cave Run 示例](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/caverun)就是这样锁定横屏的。NSGo 在 [界面方向](https://github.com/nsgo-dev/nsgo/blob/main/docs/public/zh/services.md#界面方向) 中说明了这一 API。

## 视频设置

`Video` 把玩家设置中的显示部分（`save.DisplaySettings`）与窗口分辨率应用到窗口和 `gameloop.Loop`：窗口模式或在所选显示器上全屏，桌面端窗口模式按所选分辨率居中调整窗口，限制循环每秒绘制的帧数，并在开启 `AutoDropLowPower` 时，于系统处于低电量模式或严重、危急热压力期间改用更低的上限。它不附带 UI：设置界面编辑 `save.Settings`、保存并再次应用，游戏在启动时应用已保存的设置：

```go
loop := &gameloop.Loop{Update: update, Draw: draw}
video := &screen.Video{
	Loop:             loop,
	NativeWindowSize: core.Size{Width: 960, Height: 540},
	OnWindowChanged: func(d save.DisplaySettings) {
		// 玩家按 Escape 或使用浏览器/系统控件切换全屏后，同步设置界面或已保存设置。
	},
}
store := save.NewStorageSettingsStore(cx.Storage(), "mygame")

loop.Run(cx)
video.Run(cx)
settings, err := store.LoadAndApply(save.SettingsTargets{ApplyDisplay: video.Apply})
// 在 Web 上挂载游戏输入视图（或在按下回调中调用 video.ApplyPending()），让启动时延后的全屏设置在首次按下时生效。
video.Attach(&gameView)
```

| 字段 / 方法 | 作用 |
| --- | --- |
| `Fullscreen` | 在所选显示器上全屏，或使用窗口模式。 |
| `DisplayID` | 显示器在 `cx.Env().Displays()` 中的 ID；跨启动和显示器变化保持不变，因此提供显示器选项的 UI 应设置它。 |
| `DisplayIndex` | 当 `DisplayID` 为空或该显示器未连接时，按 `Displays()` 中的位置选择显示器；超出范围则保留窗口当前所在的显示器。 |
| `FrameCap` | 每秒最多绘制的帧数（即循环的 `DrawRate`），为 0 时不限制。更新仍按 `Loop.Rate` 进行。循环也会请求显示器按该频率刷新，在平台支持时减少被上限限制的游戏的唤醒次数（[Loop](loop.md#让显示器匹配更新频率matchdisplaytorate)）。 |
| `AutoDropLowPower` | 在 `cx.Env().LowPowerMode()` 开启或 `ThermalState()` 为严重、危急期间，把上限降到 `Video.LowPowerCap`（为 0 时取 30），更低的 `FrameCap` 保持不变；条件解除后恢复原上限。 |
| `ApplyResolution(w, h)` | 在桌面端窗口模式下按所选尺寸（单位：点）调整窗口并在当前显示器工作区居中（`0, 0` 恢复 `Video.NativeWindowSize`，未设置时回退到 `Run` 启动时记录的初始窗口尺寸）。全屏期间记住该选择，退出全屏回到窗口模式时生效；全屏渲染分辨率缩放待画布分辨率缩放能力落地后接入。 |

只有设置改变了全屏、显示器或窗口分辨率，或者首次 `Apply` / `ApplyResolution` 时设置与窗口当前状态不同，`Video` 才会请求窗口切换，因此应用其他设置不会撤销玩家通过系统自带控件退出全屏或手动调整窗口大小的操作。在 `Run` 之前应用的设置与分辨率会在 `Run` 启动时生效；释放调用 `Run` 的所有者与调用它返回的 `stop` 效果相同，都会恢复帧率上限并停止发送窗口请求。`Run` 生效期间，`Video` 会监听 `cx.Env().FullScreen()`：当窗口在 `Video` 请求之外进入或退出全屏（例如玩家按 Escape 或使用浏览器/系统控件）时，`Video` 会更新 `Video.Settings()` 返回的设置并调用 `Video.OnWindowChanged`。`Video.FrameCap()` 返回当前生效的上限，`Video.Dropped()` 报告上限是否已被降低，`Video.Resolution()` 返回最近传入 `ApplyResolution` 的分辨率（原生/未设置时为零值）；在 `Run` 生效期间于组件或副作用中读取时，`FrameCap` 与 `Dropped` 会随功耗状态变化而更新，设置的变化则通过设置界面自己调用的 `Apply` 传入；`screen.DisplayID`、`screen.Constrained`、`screen.CanFullScreen` 与 `screen.SupportsWindowResolution` 向设置界面提供显示器选择、功耗判定规则、当前平台是否支持全屏以及是否支持调整窗口分辨率的判断。全屏在 macOS（以独立空间的原生全屏）、Windows 和 Linux 上生效。在 Web 上，浏览器只在用户手势期间允许进入全屏，因此启动时应用的已保存全屏设置不会立即请求，而是标记为待生效（`Video.PendingFullScreen()`），待 `Video.Attach` 挂载的视图收到首次按下（或在按下回调中调用 `Video.ApplyPending()`）时再发送请求；在设置按钮中交互切换全屏则会立即请求。Android、iOS 以及手机浏览器（如 iPhone Safari）无法进入全屏（`screen.CanFullScreen(cx.Env())` 返回 `false`）。窗口分辨率在 macOS、Windows 和 Linux 上生效；手机、平板和 Web 会忽略它（`SupportsWindowResolution` 返回 `false`）。由于 NSGo v0.3.4 尚未提供交换间隔控制，`save.DisplaySettings.VSync` 当前不会被应用。帧率上限在所有平台生效。
