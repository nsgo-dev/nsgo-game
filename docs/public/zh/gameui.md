---
title: gameui
description: 画布内的 HUD、菜单和设置界面，支持主题、布局和手柄焦点。
group: 界面与玩法
order: 59
---

`game/gameui` 用于在 `core.Drawing` 中直接绘制风格化的游戏内菜单与 HUD 控件，支持盒式布局、虚拟分辨率缩放、基于动作的 2D 空间焦点导航，以及锚定到 2D 世界坐标的原生 NSGo 叠加视图。

```go
import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
)
```

## 无窗口程序

`gameui` 中除桌面集成以外的全部内容位于 `game/pkg/gameui/gamewidget`，它既不导入 NSGo 的 `desktop` 包，也不导入 `ui` 包。`gameui` 以相同名称重新导出 `gamewidget` 的每个标识符，因此 `gameui.Theme` 与 `gamewidget.Theme` 是同一个类型，游戏照常导入 `gameui` 即可。只有 `GuardQuit`、`QuitConfirmation` 和 `TitleBarDragRegion` 需要窗口，留在 `gameui` 中。`resource`、`animclip`、`sceneformat` 和 `scenemodel` 构建在 `gamewidget` 之上，所以不开窗口就渲染场景或读取主题与界面文件的程序（例如命令行渲染器）不会链接窗口相关的包；这类程序自己也应导入 `gamewidget`。

## 布局容器、控件与 `Root`

用布局容器（`Panel`、`VBox`、`HBox`、`Grid`、`Flow`、`AspectBox`、`Scroll`、`Tabs`、`SplitContainer`）和控件（`Label`、`Button`、`Toggle`、`Slider`、`SpinBox`、`List`、`Tree`、`ColorPicker`、`ColorButton`、`ProgressBar`、`ImageProgress`、`Spacer`）组装控件树，再用 `Root` 包装：

```go
theme := gameui.DefaultTheme()

resumeBtn := &gameui.Button{Text: "继续游戏", OnClick: resumeGame}
volumeSlider := &gameui.Slider{Label: "音量", Min: 0, Max: 1, Value: 0.8, Step: 0.1, OnChange: setVolume}
muteToggle := &gameui.Toggle{Label: "静音", Style: gameui.ToggleSwitch, OnChange: setMuted}

menu := &gameui.Panel{
	Width:   320,
	Padding: core.All(16),
	Child: &gameui.VBox{
		Spacing: 10,
		Align:   gameui.AlignStretch,
		Children: []gameui.Widget{
			&gameui.Label{Text: "已暂停", TextAlign: core.TextAlignCenter},
			resumeBtn,
			volumeSlider,
			muteToggle,
		},
	},
}

uiRoot := gameui.NewRoot(menu)
uiRoot.Theme = &theme
```

在 `Canvas.Draw` 中调用 `uiRoot.Draw(d, bounds)`（内部自动执行 `Layout` 并包裹在 `Save`/`Restore` 中，不会污染调用方的画布状态）。指针与键盘事件通过 `OnPointerMove`、`OnPointerDown`、`OnPointerUp`、`OnPress` 和 `OnKeyDown` 派发。

可通过 `Theme`、`NineSlice` 九宫格边框（`NineSlice.FrameDrawer()`、`NineSliceStateFrame`，支持通过 `TileCenter: true` 将中心区域按原始尺寸平铺而非拉伸）以及自定义的 `TextDrawer` / `TextMeasurer` 钩子接入位图字体与自定义皮肤。

### 主题样式

`Theme.Styles` 为各类控件提供逐状态的外观，键是控件类型（`StyleTypeButton`、`StyleTypeLabel`、`StyleTypePanel`、`StyleTypeToggle`、`StyleTypeSlider`、`StyleTypeList`、`StyleTypeProgressBar`、`StyleTypeTextField`、`StyleTypeScrollbar`）或变体名。`WidgetStyle` 为 `Normal`、`Hover`、`Pressed`、`Disabled` 与 `Focus` 各保存一个 `StateStyle`（`Box`、`TextColor` 和文本偏移 `Offset`），以及合并到 `Theme.Font` 之上的 `Font`。控件的 `Variation` 字段选用一个具名样式，该样式的 `Base` 指向它所扩展的类型或另一个变体：`Button`、`Dropdown`、`MenuButton` 与 `ColorButton` 按 `StyleTypeButton` 解析；`Label` 与 `RichLabel` 按 `StyleTypeLabel`；`Toggle` 按 `StyleTypeToggle`；`Slider` 按 `StyleTypeSlider`；`List`（逐行）、`ScrollList` 与 `Tree` 按 `StyleTypeList`；`ProgressBar` 按 `StyleTypeProgressBar`；`TextField`、`TextArea` 与 `SpinBox` 按 `StyleTypeTextField`；`Panel`、`Tabs`、`SplitContainer` 与 `ColorPicker` 按 `StyleTypePanel`。透明布局容器（`VBox`、`HBox`、`Grid`、`Flow`、`AspectBox`、`Scroll`、`ScreenCanvas`）默认不绘制边框，设置 `Variation` 后按 `StyleTypePanel` 绘制。

在 `Panel`、`VBox`、`HBox`、`Flow`、`Grid`、`ScreenCanvas` 或 `SplitContainer` 上设置 `ClipContents: true`（在 `*.screen.yaml` 中为 `clipContents: true`），即可将溢出的子控件绘制与指针命中测试同时裁剪在容器边界内（圆角面板会同步遵循 `CornerRadius`）。

### 更多交互控件（`SplitContainer`、`Tree`、`SpinBox`、`ColorPicker`、`ColorButton`）

- **`SplitContainer`**：按水平（`SplitHorizontal`）或垂直（`SplitVertical`）方向排布两个窗格（`First`、`Second`）及可拖拽分隔条（`SplitRatio`、`SplitOffset`、`MinFirst`、`MinSecond`、`GrabberWidth`、`Draggable`、`Collapsed`、`OnSplitChanged`），支持指针拖拽（中途隐藏、禁用或取消时自动解除捕获）与聚焦时的键盘/手柄调节。
- **`Tree`**：绘制可折叠的层级树列表（`TreeItem` 包含 `ID`、`Text`、`Icon`、`Expanded`、`Selectable`、`Disabled`、`Children` 以及可选的 `Columns`/`ColumnTitles`），支持展开/折叠箭头切换（`OnToggle`）、选中（`SelectedID`、`OnSelect`）、激活（`OnActivate`）、滚轮滚动与裁剪、防环遍历以及键盘/手柄左/右展开折叠和上/下导航。
- **`SpinBox`**：数值步进输入框（`Value`、`Min`、`Max`、`Step`、`Precision`、`Prefix`、`Suffix`、`Wrap`、`Editable`、`OnChange`），支持 `-`/`+` 按钮、滚轮步进、直接键盘输入（`Enter` 提交、`Escape` 还原）、手柄左右步进以及 NaN/Inf/上下界钳位。
- **`ColorPicker` 与 `ColorButton`**：交互式 HSV/RGB(A) 取色器（`Color`、`ShowAlpha`、`ShowHex`、`Presets`、`OnChange`），支持 SV 选色板拖拽、色相条与可选透明度条拖拽、`#RGB`/`#RRGGBB`/`#RRGGBBAA` 十六进制显示与编辑、预设色块，以及键盘/手柄微调（按住 `Shift` 细调，Confirm/LB/RB 切换编辑区域）。`ColorButton` 绘制紧凑色块按钮，激活后弹出锚定浮动 `ColorPicker`，关闭时自动恢复焦点。

每个属性逐状态解析：按下时依次查 `Pressed`、`Hover`、`Normal`；悬停时查 `Hover`、`Normal`；禁用时查 `Disabled`、`Normal`。同一状态内先查变体再查其基础样式，因此只设置了 `Normal` 的 `danger_button` 仍会使用按钮类型的悬停与按下边框。`Focus` 的 `Box` 会画在获得焦点的控件之上，代替焦点框。

`WidgetStyle.Parts` 为控件在边框之外绘制的各个部件提供 `PartStyle`（每个状态一个边框），键是 `StyleParts` 列出的名称：滑块有 `StylePartTrack`、`StylePartFill` 与 `StylePartThumb`；开关与复选框有 `StylePartTrack`、`StylePartKnob`（开关）与 `StylePartCheck`（选中时画在轨道之上）；进度条有 `StylePartFill`；`StyleTypeScrollbar` 有 `StylePartTrack` 与 `StylePartThumb`，用于 `Scroll` 与 `Tree` 的滚动条，或它们的 `ScrollbarVariation` 指定的变体。部件按 `Box` 的规则解析；没有边框的部件，以及设置了自身 `FillColor` 的进度条，沿用主题颜色。

`StyleBox` 绘制四类边框：`StyleBoxFlat`（填充色、逐边边框宽度、逐角圆角、投影）、`StyleBoxImage`（一个 `NineSlice`）、`StyleBoxLine`（水平或垂直线）与 `StyleBoxShader`（通过 `Drawing.DrawShader` 或 `Drawing.SetShader` 绘制 `UIMaterial`，着色器不可用时回退到 `Image`、扁平填充/边框或 `FallbackColor`）。`Expand` 让任一类边框超出控件范围绘制，但不改变布局。控件自身的 `DrawBackground`、`FrameDrawer`、`NineSlice` 或 `Background` 仍优先于样式的 `Box`，样式的 `Box` 又优先于 `Theme.ButtonFrame`、`Theme.PanelFrame` 与 `Theme.FrameDrawer`。没有 `Styles` 的主题绘制效果与之前相同。

```go
theme := gameui.DefaultTheme()
normal := &gameui.StyleBox{Fill: core.RGB(0x2b3a2e), BorderColor: core.RGB(0x5d7a52), BorderWidth: core.All(2), Radius: gameui.UniformCorners(6)}
hover := &gameui.StyleBox{Fill: core.RGB(0x36493a), BorderColor: core.RGB(0x86a874), BorderWidth: core.All(2), Radius: gameui.UniformCorners(6)}
theme.Styles = map[string]gameui.WidgetStyle{
	gameui.StyleTypeButton: {Normal: gameui.StateStyle{Box: normal}, Hover: gameui.StateStyle{Box: hover}, Pressed: gameui.StateStyle{Box: hover, Offset: core.Point{Y: 1}}},
	"danger_button":        {Base: gameui.StyleTypeButton, Normal: gameui.StateStyle{Box: &gameui.StyleBox{Fill: core.RGB(0x7a2b2b), Radius: gameui.UniformCorners(6)}}},
}
quit := &gameui.Button{Text: "Quit", Variation: "danger_button"}
```

`Panel.Theme` 用另一个主题为面板及其整个子树进行布局和绘制；它的零值字段取 `DefaultTheme` 的值，文本缩放沿用继承下来的值。`Theme.WithReload(revision, reload)` 让运行中的 `Root.Theme` 或 `Panel.Theme` 在底层 `resource.Library` 修订号递增时自动刷新。主题资源文件可以保存同样的样式（见[资源](resources.md#theme)），屏幕文件可以指定主题和变体（见[主题与变体](#主题与变体)）。

### 着色器材质（`UIMaterial` 与 `StyleBoxShader`）

将 `*gameui.UIMaterial` 绑定到 `StyleBox.Material`（配合 `StyleBoxShader`、`StyleBoxImage` 或 `StyleBoxFlat`）或直接赋给 `Panel`、`Button`、`ProgressBar`、`ImageProgress`、`Image`、`ColorRect`、`VBox`、`HBox`、`ScreenCanvas`，即可在 `Save`/`Restore` 中发出 `Drawing.DrawShader`（过程化填充与边框）或 `Drawing.SetShader`/`Drawing.ClearShader`（着色精灵与九宫格）。内置五个预编译的 Kage 预设，首次使用时经 `PresetShader` 加载：`SheenSweep`、`NeonGlowBorder`、`Dissolve`、`ChromaticGlitch` 与 `RadialCooldownGlow`，uniform 同时支持 `core.AnimatedNode` 帧时钟值。设置 `UIMaterial.Disabled` 或 `Theme.DisableShaders` 可回退到纯色/图像绘制（不支持着色器的构建目标会自动回退）。

```go
cardBox := &gameui.StyleBox{
	Kind:     gameui.StyleBoxShader,
	Fill:     core.RGB(0x182436),
	Radius:   gameui.UniformCorners(8),
	Material: gameui.NeonGlowBorder(core.Uniforms{"Time": 0.5}),
}
equipBtn := &gameui.Button{
	Text:     "装备",
	Material: gameui.SheenSweep(core.Uniforms{"Intensity": 0.8}),
}
_, _ = cardBox, equipBtn
```

### 背景模糊与毛玻璃（`BackdropEffect`、`BackdropOverlay`、`BackdropFallback`）

将 `*gameui.BackdropEffect`（`BlurRadius`、`Saturation`、`Tint`、`Material`、`GlassEffect`）绑定到 `Panel`、`StyleBox`、`VBox`、`HBox`、`Grid`、`Flow`、`AspectBox`、`Scroll`、`Tabs`、`Button`、`ColorRect`、`ScreenCanvas`、`LayerOptions.Backdrop` 或 `*.screen.yaml` 的 `backdrop:` 字段，即可在 HUD 面板与模态菜单后方实时模糊游戏画面。

将 `BackdropOverlay.Node(cx)` 挂载在 `gameui` `core.Canvas` 之后、2D 游戏画布或 3D `gpu.View`（通过 `scene.Overlay3D.Backdrop`）之上，并设置 `Root.BackdropOverlay` 或 `Layers.BackdropOverlay`。`Root.Draw` 与 `Layers.Draw` 会按物理窗口坐标收集可见的 `BackdropRegion`（完整遵循 `Viewport` 缩放、`Transform`、`Scroll` 裁剪、`Hidden` 与模态层级顺序），并将它们同步到 `PointerEventsNone` 原生 `core.View` 节点；几何未变化时每帧零分配。对于单画布合成或不支持原生背景滤镜的目标，可挂接 `NewBackdropFallback()` 并通过 `SetSource` 传入背景帧启用下采样可分离 CPU 模糊；未提供背景图像或原生叠层时，表面会干净退化为 `BackdropEffect.Tint` 填充。

```go
backdrop := gameui.NewBackdropOverlay(cx)
glassPanel := &gameui.Panel{
	Width:        220,
	Height:       96,
	CornerRadius: 12,
	Backdrop: &gameui.BackdropEffect{
		BlurRadius:  16,
		Saturation:  1.35,
		Tint:        core.RGBA(0x0f172a, 0.45),
		Material:    core.BackdropRegular,
		GlassEffect: true,
	},
}
glassRoot := gameui.NewRoot(glassPanel)
glassRoot.BackdropOverlay = backdrop
glassRoot.Draw(d, bounds)
```

### 嵌入式 3D 视口（`SubViewport3D`、`SubViewport3DOverlay`）

`gameui.SubViewport3D`（以及 `*.screen.yaml` 中的 `viewport3d` 节点）可在常规的 `Panel`、`HBox`、`VBox`、`Grid`、`Scroll` 与 `Tabs` 布局中嵌入有界实时 3D 视图，完整参与焦点、裁剪、`Transform`、`TransparentBackground` 透明合成、MSAA（`1` 或 `4`；`2` 会提升至 `4`）与 DPR 自适应缩放。通过统一的 `SubViewport3DRenderer`（如 `scenemodel.NewSubViewport3DRenderer` 或 `scenemodel.ScreenViewports3D`）在单一控件 API 下支持两种渲染模式：

- **硬件 GPU 模式**（`SubViewport3DGPU`，或在挂载 `Root.SubViewport3DOverlay` / `Layers.SubViewport3DOverlay` 时的 `SubViewport3DAuto`）：将有界的 `PointerEventsNone` `gpu.View` 同步到经 `Viewport` 映射的物理窗口区域，几何未变时零分配，并在 `Hidden`、完全被裁剪或尺寸为零时自动挂起。在视图树中将 `SubViewport3DOverlay.Node(cx)` 与 UI `core.Canvas` 并列挂载——画布在视口后方绘制不透明背景时挂在画布之上；需要让边框、提示框或模态层压在 3D 表面之上时，则挂在带透明镂空的画布之下，并设置 `SubViewport3DOverlay.BelowCanvas`。挂在画布之上时，3D 表面会遮住其上方绘制的画布内容，因此当某个 Root 打开弹出菜单或屏幕键盘，或其上方存在模态、调暗、背景模糊或弹出菜单层时，该 Root 的视口会退出覆盖层：`SubViewport3DGPU` 只显示 `Background`，`SubViewport3DAuto` 改为软件渲染。提示框与拖放预览仍位于 3D 表面之下。
- **离屏 / 软件回退**（`SubViewport3DSoftware`，或无 GPU 时的 `SubViewport3DAuto`）：按需（`SubViewport3DUpdateOnDemand`）或按固定 `RefreshRate` Hz（`SubViewport3DUpdateAlways`）渲染到缓存的 `core.ImageSource`，在常规控件 Z 序内直接合成进 UI 画布，适用于无头测试、单画布 UI 与非 GPU 目标。使用 `RefreshRate > 0` 定时刷新或 `AutoRotateSpeed` 自动旋转时，请在固定循环中调用 `Root.Update(dt)`、`Layers.Update(dt)` 或 `vp.Update(dt)`。

将 `Interaction` 设为 `SubViewport3DInteractionTurntable` 或 `SubViewport3DInteractionOrbit` 可开启内置指针拖拽、滚轮缩放与手柄环绕/缩放控制（`PointerHandler` / `NavHandler`），消费已处理的输入而不向外部 `Scroll` 或 `Tabs` 泄漏；调用 `UseMinimapPreset`（或 `NewMinimapCamera`）可配置正交俯视 3D 小地图相机预设；将 `Preset` 设为 `SubViewport3DPresetScene` 则使用场景自带的相机（`scenemodel.SubViewport3DOptions.CameraID` 或活动相机）渲染。

```go
vp3dRenderer, _ := scenemodel.NewSubViewport3DRenderer(builtScene, scenemodel.SubViewport3DOptions{})
vp3dOverlay := gameui.NewSubViewport3DOverlay(cx)
preview := gameui.NewSubViewport3D(vp3dRenderer)
preview.Width, preview.Height = 240, 240
preview.TransparentBackground = true
preview.MSAA = 4
preview.Interaction = gameui.SubViewport3DInteractionTurntable
previewRoot := gameui.NewRoot(preview)
previewRoot.SubViewport3DOverlay = vp3dOverlay
// 将 vp3dOverlay.Node(cx) 与 UI Canvas 并列挂载，并在循环中调用 previewRoot.Update(dt)。
_ = vp3dOverlay.Node(cx)
previewRoot.Update(dt)
previewRoot.Draw(d, bounds)
```

`Slider.ValueText` 可选地格式化右对齐的数值读数。布局会为格式化后的最小值和最大值中较宽的文本预留空间，因此数值从 `0%` 变成 `100%` 时滑轨不会移动。滑轨末端还会按旋钮半径和边框宽度内缩，最大值时旋钮仍保持在滑块边界内。

```go
volumeSlider := &gameui.Slider{
	Label: "音量", Min: 0, Max: 100, Value: 80,
	ValueText: func(value float32) string { return fmt.Sprintf("%d%%", int(value)) },
}
```

### 图像填充进度条（`ImageProgress`）

`ImageProgress` 是一个只读进度表，由最多三层图像按 under → progress → over 的顺序叠加绘制，适合扁平 `ProgressBar` 无法表达的 Boss 血条和华丽仪表。每一层都是 `NineSlice`，因此进度图像在任意数值、任意控件尺寸下都能保持四角盖帽不变形；某一层为 nil 时退回纯色填充（under 层用 `TrackColor`，progress 层用 `FillColor`）。`Fill` 决定数值如何显露 progress 层：`left_to_right`（默认）、`right_to_left`、`top_to_bottom`、`bottom_to_top`、`center_h`、`center_v`，以及径向扇形的 `clockwise` 与 `counter_clockwise`——扇形从 `StartAngle` 度开始（0 指向右侧，正值为顺时针），扫过 `Span` 度（0 默认 360）。

```go
bossBar := &gameui.ImageProgress{
	Under:      &gameui.NineSlice{Image: core.Src("asset:ui/bar_back.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Progress:   &gameui.NineSlice{Image: core.Src("asset:ui/bar_fill.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Over:       &gameui.NineSlice{Image: core.Src("asset:ui/bar_frame.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Fill:       gameui.FillLeftToRight,
	Min:        0,
	Max:        100,
	Value:      bossHP,
}
```

## 虚拟分辨率缩放（`Viewport`）

将 `Viewport` 赋给 `Root.Viewport`（或调用 `Root.DrawWithViewport`），即可按固定虚拟分辨率排版菜单并在各种屏幕比例下稳定缩放：

```go
vp := gameui.NewViewport(1280, 720, gameui.ScaleFit) // ScaleFit、ScaleFill、ScaleStretch、ScaleInteger、ScaleExpand
vp.LetterboxColor = core.RGB(0x080a10)
uiRoot.Viewport = &vp

// 在 Canvas.Draw 中：
vp.SetWindowSize(canvasBounds.Size)
uiRoot.Draw(d, canvasBounds)
```

`Root` 会在命中测试时自动通过 `Viewport.WindowToVirtual` 转换窗口坐标，并在 `ScaleFit` 或 `ScaleInteger` 存在留边时绘制信箱黑边。`ScaleExpand` 与 `screen.ModeExpand` 数学一致：保持等比缩放并将虚拟画布的宽或高扩展至填满宿主窗口，不留黑边也不裁切。

## 空间动作焦点导航（`SpatialNavigator`）

面向手柄与键盘驱动的网格或多列菜单，将 `Root` 与 `SpatialNavigator` 搭配使用：

```go
nav := gameui.NewSpatialNavigator(uiRoot)
nav.WrapAround = true
nav.OnBack = closeMenu
nav.SetOverrides(resumeBtn, gameui.NavOverrides{Up: muteToggle})

// 在 gameloop.Loop.Update 中桥接 game/input 动作：
nav.StepActions(func(a gameui.NavAction) bool {
	switch a {
	case gameui.NavUp:
		return actions.JustPressed("ui_up")
	case gameui.NavDown:
		return actions.JustPressed("ui_down")
	case gameui.NavLeft:
		return actions.JustPressed("ui_left")
	case gameui.NavRight:
		return actions.JustPressed("ui_right")
	case gameui.NavConfirm:
		return actions.JustPressed("ui_confirm")
	case gameui.NavBack:
		return actions.JustPressed("ui_back")
	case gameui.NavPrevTab:
		return actions.JustPressed("ui_prev_tab")
	case gameui.NavNextTab:
		return actions.JustPressed("ui_next_tab")
	default:
		return false
	}
})
```

在 `Root` 与 `Layers` 中，`NavPrevTab` 和 `NavNextTab` 还会自动映射到手柄 `ButtonLB`/`ButtonRB` 与键盘 `[` / `]`（以及未被其他控件消费时的 `PageUp`/`PageDown`），用于切换当前 `Tabs` 选项卡。将焦点移入 `Scroll` 容器内部的子控件时，`SpatialNavigator` 与 `Root.MoveFocus` 会自动将该子控件滚动到可见区域。

通过 `Root.FocusRing`、`Theme.FocusRing` 或 `SpatialNavigator.FocusRing` 上的 `FocusRingStyle` 可自定义焦点框（包括虚线样式或自定义 `Draw` 回调）。

单开关操作可启用确定性的自动扫描，并在固定循环中推进扫描。选中动作会激活当前焦点控件：

```go
nav.SetScanOptions(gameui.ScanOptions{Enabled: true, Interval: 1200 * time.Millisecond, Select: gameui.NavConfirm})
nav.Step(dt)
```

`Loops` 为正数时表示完成指定轮数后暂停。单开关输入可调用 `ScanSelect`，焦点框会持续显示扫描位置。

## 模态层与弹窗栈（`Layers`）

使用 `Layers` 在基础 HUD `Root` 上叠加暂停菜单、设置界面、确认弹窗以及非模态提示条（toast / tooltip）：

```go
layers := gameui.NewLayers(hudRoot) // 基础层

dlg := layers.Push(confirm.Root, gameui.LayerOptions{
	Modal:             true,                     // 拦截下层的指针、触控、键盘与导航输入
	Dim:               core.RGBA(0x000000, 0.5), // 在该层下方绘制半透明压暗遮罩
	CloseOnBack:       true,                     // NavBack / Escape / 手柄 East 弹出该层
	CloseOnTapOutside: true,                     // 点击对话框内容外区域时弹出该层
	OnClose:           func() { resume() },
})

// 可直接推入已构建的 *.screen.yaml 屏幕（复用 built.Navigator）或 SettingsMenu：
layers.PushScreen(builtScreen, gameui.LayerOptions{Modal: true, Dim: core.RGBA(0x000000, 0.5), CloseOnBack: true})
layers.PushSettings(settingsMenu, gameui.LayerOptions{Modal: true, Dim: core.RGBA(0x000000, 0.5), CloseOnBack: true})

// 通过 Pop 或图层句柄关闭：
layers.Pop() // 或 dlg.Close()

// 在 Canvas.Draw 中按从下到上的顺序绘制（含压暗遮罩）：
layers.Draw(d, bounds)

// 将输入转发给图层栈（路由到最顶层的模态层；非模态层允许输入透传）：
// - 指针 / 触控：layers.OnPointerMove / OnPointerDown / OnPointerUp / OnPress / OnTouch
// - 键盘：       layers.OnKeyDown(ev)
// - 逻辑动作：   layers.StepActions(pressed) / layers.HandleAction(act)
// - 手柄：       layers.StepGamepad(gamepad.Pads(cx)) / layers.SyncGamepad(pads)
// - 动画 / 扫描：layers.Update(dt)
```

- **逐层焦点与恢复**：每一层都有独立的 `SpatialNavigator`。推入模态层时会保存并清除下层当前获得焦点的控件（同时清除下层的悬停与按压状态），再聚焦 `InitialFocus` 或新层的第一个可聚焦控件；弹出时自动恢复到先前保存的控件（若原控件已被隐藏或禁用，则回退到下层第一个可聚焦控件）。即使中间层乱序调用 `Close()`，其待恢复焦点也会转交给上层模态，待上层关闭后正确恢复。
- **输入拦截与关闭**：模态层会阻止指针、触控、键盘、手柄与 `NavAction` 到达下层并返回 `true`，防止对话框背后误触游戏逻辑。`CloseOnBack` 与 `CloseOnTapOutside` 每次只关闭最顶层；非模态层（`Modal: false`，如提示条、悬浮提示）不会抢占焦点，并让未处理的输入透传到下层。
- **集成 `SettingsMenu`**：`PushSettings` 无需修改 `SettingsMenu` 的 API 即可将其作为图层推入，完整保留 LB/RB 与 `[`/`]` 切页、选项循环以及改键捕获（捕获状态下按 Escape 或 `NavBack` 只取消捕获而不会误关设置层，按手柄任意按键包括 East 则会绑定该按键而不会关闭设置层）。
- **可选开合动画**：在 `LayerOptions.OpenClip` 或 `CloseClip` 中传入任意 `LayerClip`（例如 `*animclip.Player` 或 `*tween.Timeline`），并在固定步长循环中调用 `layers.Update(dt)` 推进；省略时立即打开或关闭。
- **模态背景模糊**：设置 `LayerOptions.Backdrop`（`*gameui.BackdropEffect`）可模糊模态层下方的游戏画面。模糊半径与不透明度会随 `OpenClip`/`CloseClip` 平滑过渡；未设置动画片段时，可通过 `LayerOptions.BackdropFade` 指定淡入淡出时长。

以下 macOS 截图展示了打开确认弹窗前聚焦在 **Quit to Title** 上的暂停菜单，以及推入带压暗遮罩的模态确认层后焦点切到 **Cancel** 的效果。[打开前](../../screenshots/modal-layers/before.png)、[打开后](../../screenshots/modal-layers/after.png)。

## 开箱即用的设置菜单（`SettingsMenu`）

`SettingsMenu` 提供一套可直接接入的五标签设置界面，覆盖 **音频**（静音、主音量、可配置音频总线音量、单声道音频与左右平衡）、**视频**（窗口/全屏模式、桌面端窗口分辨率、缩放模式、整数缩放、画质预设与帧率上限；由于 NSGo 尚未提供交换间隔控制，垂直同步默认隐藏，可通过 `ShowVSync` 显式开启）、**控制**（支持按键与手柄按键捕获和重置的动作改键、按设备的视角灵敏度、轴反转、摇杆死区、扳机阈值与震动强度；设置 `ShowCameraSettings` 时还包括视野、镜头摇晃、镜头摆动与运动模糊）、**语言**（地区/语言选择）以及 **无障碍**（左侧为 **字幕** 分组，含总开关、对话/背景闲聊/音效分类型开关、字号预设、背景色、背景透明度滑块、文字颜色、说话人分色开关以及叠加在明/暗双色块上的实时字幕预览；右侧为 **显示与辅助** 分组，含文本缩放、高对比度、减少动态效果、屏幕震动、减弱闪烁、色盲模式、游戏速度、无敌模式、自动瞄准与长按转切换）。

模板可以使用 `gameui.FirstLaunchSettings` 在首次播放声音前显示无障碍提示。它提供单操作继续按钮，默认开启字幕，并通过和 `SettingsMenu` 相同的 `save.DefaultSettingsStore` 保存完成标记：

```go
first := gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
	Store: save.NewStorageSettingsStore(cx.Storage(), "game"),
	OnMoreOptions: func() { openSettingsAccessibility() },
})
// 把 first.View(cx) 放在根节点子元素的最后；点击继续后它会自行移除。
```

提示只需一次操作即可跳过，可通过 `FirstLaunchSettingsConfig.Text` 本地化。只有设置了 `OnMoreOptions` 时才会显示“更多选项”按钮。继续操作会保留玩家的其他设置（包括已有的 `Custom` 键），并把完成状态记录在 `first_launch_accessibility_complete` 键下，之后启动时不再渲染任何内容。

菜单通过 `save.DefaultSettingsStore` 持久化玩家设置（与 `a11y.NewAssistFromSettings(cx, store)` 直接共享同一份存储），并通过 `save.SettingsTargets`（`save.Apply`）与 `SettingsMenuConfig.Video`（`screen.Video.ApplyResolution`）将校验后的设置派发到各子系统：

```go
store := save.NewStorageSettingsStore(cx.Storage(), "mygame")
assist := a11y.NewAssistFromSettings(cx, store)
menu := gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
	Store: store,
	Env:   cx.Env(), // 自动隐藏当前平台不支持的窗口模式/分辨率项，并同步全屏状态与系统无障碍默认值
	Video: video,    // 在 Apply/Save 时通过 video.ApplyResolution 应用窗口分辨率
	Targets: save.SettingsTargets{
		Sound:              mixer,
		ApplyDisplay:       video.Apply,
		ApplyBindings:      func(b map[string][]string) error { gameui.ApplyBindingsToActions(actions, b, true); return nil },
		ApplyLocale:        setLocale,
		ApplyAccessibility: assist.ApplySettings,
	},
	OnBack: closeSettings,
})

// 在 Canvas.Draw 中绘制：
menu.Draw(d, bounds)

// 转发鼠标、触摸、键盘与手柄输入：
// - 指针：menu.OnPointerMove / OnPointerDown / OnPointerUp / OnPress
// - 触摸：menu.OnTouch(ev)
// - 键盘：menu.OnKeyDown(ev)
// - 手柄：menu.StepGamepad(gamepad.Pads(cx))（十字键/左摇杆导航，A 确认，B 返回，LB/RB 切换标签页，并支持按键改键捕获）
```

- 使用 `SettingsResolutionFrom` / `SetSettingsResolution`、`ParseSettingsResolution` 和 `ApplySettingsResolution` 读写并应用保存在 `save.Settings.Custom` 中的分辨率选项。减弱闪烁现已迁入 `save.AccessibilitySettings.ReduceFlashes`（加载旧文件时自动从 `Custom["reduce_flashes"]` 迁移；`SettingsReduceFlashesFrom` 与 `SetSettingsReduceFlashes` 保留为已弃用的兼容封装）。传入 `Env: cx.Env()` 可在手机、平板和 Web 上自动隐藏分辨率项（或通过 `HideResolution: true` 手动隐藏），仅在游戏将 `save.DisplaySettings.VSync` 接到真实的底层开关时才设置 `ShowVSync: true`。
- 带 3D 相机的游戏设置 `ShowCameraSettings: true` 以显示 `save.CameraSettings` 各行，并把 `SettingsTargets.ApplyControls` 接到 `input.ApplyControlSettings` 与 `input.ApplyControlSettingsToHaptics`、把 `SettingsTargets.ApplyCamera` 接到 `scene3d.Camera.ApplyCameraSettings` 及相机控制器的同名方法。`ResetControls`（**Reset Controls to Defaults** 一行）也会还原这些偏好。
- 传入 `Env: cx.Env()` 后，未手动修改过的“减少动态效果”、“高对比度”和“文本缩放”会跟随系统无障碍设置（`Env.ReduceMotion()`、`Env.IncreaseContrast()`、`Env.FontScale()`），点击重置后再次恢复跟随系统。关于无障碍设置的完整端到端串联（包括 `postfx.Flash`/`Shake`、字幕、触控热区与发布前核查清单），见[无障碍指南](accessibility-guide.md)。
- 使用 `FormatBindingToken`、`ParseBindingToken`、`FormatBindingLabel`、`GamepadButtonToken` 与 `ApplyBindingsToActions` 在 `save.Settings.Bindings` 和 `input.Actions` 之间双向转换。
- 为不能共用同一绑定的动作设置 `SettingsAction.Group`。`SettingsMenuConfig.OnConflict` 可选择 `ConflictSwap`（默认，将被替换的绑定移给冲突动作）、`ConflictClear`（从其他动作移除该绑定）或 `ConflictRefuse`（保持捕获状态并报告冲突）。状态行文字是 `SettingsText.ConflictStatus`，一个 `fmt` 格式字符串，其中的 `%s` 是另一个动作的标签。不同分组的动作可以共用绑定。
- 传入 `SettingsMenuConfig.DeviceTracker`，即可在当前输入设备变化时更新手柄标签。Xbox、PlayStation、Nintendo 和通用手柄会显示各自熟悉的面按钮名称；传入 `SettingsMenuConfig.Scope` 后，`keycode:` 绑定的标签会按当前键盘布局解析。

这组 macOS 截图模拟了 DualSense 手柄处于活动状态时，把已用于向左移动的 A 键绑定给跳跃。更新后的控制选项卡把向左移动换绑到空格键，显示冲突提示，并把跳跃的手柄按键标为 PlayStation Cross。[修复前](../../screenshots/controls-conflict/before.png)、[修复后](../../screenshots/controls-conflict/after.png)。
- 在玩家切换语言后调用 `SetText` 传入翻译后的 `SettingsText`；未自定义 `Theme` 时（或调用 `HighContrastTheme()`），有效高对比度开启时会自动切换到高对比度配色。
- 打开菜单时调用 `SyncGamepad`，避免用于打开设置界面的按键按住状态在菜单内立即触发。
- 在 `SettingsMenuConfig` 中传入 `Env: cx.Env()`，可在无法进入全屏的平台（`screen.CanFullScreen`，如 iOS、Android 和手机浏览器）上隐藏“窗口模式”行，并在 Web 以及按 Escape 或系统控件切换全屏后使窗口模式与 `Env.FullScreen()` 保持一致。

## 手柄重连面板

将 `ControllerReconnectPanel` 放在游戏画布之后，置于需要覆盖的视图内。根据游戏的手柄断开状态设置信号，并用同一个状态暂停游戏逻辑。等待时继续调用 `input.Actions` 的 `Step`，让它检测输入是否恢复。

```go
waiting := core.NewSignal(cx, false)
reconnectPanel := gameui.ControllerReconnectPanel(gameui.ControllerReconnectConfig{
    Visible: waiting.Get,
    Title: func() string {
        return catalog.T(language.Get(), "controller.disconnected")
    },
    Message: func() string {
        return catalog.T(language.Get(), "controller.reconnect")
    },
    Prompt: func() input.Prompt { return prompts.PromptFor("reconnect", devices) },
})
```

面板是可获得焦点的无障碍警报。游戏接受恢复的输入后，将 `waiting` 清零即可隐藏面板。可选提示会显示其简短的 `Glyph`。默认文字请玩家重新连接手柄。如果游戏也允许使用另一只手柄或键盘，请在本地化提示中说明相应选项。

## 世界坐标锚定原生视图（`AnchorOverlay`）

使用 `AnchorOverlay` 将普通原生 NSGo 视图（头顶名牌、对话气泡、聊天输入框）钉在游戏画布上的 2D 世界位置：

```go
overlay := gameui.NewAnchorOverlay(cx)
overlay.Add(&gameui.WorldAnchor{
	ID:      "npc-1",
	WorldX:  240,
	WorldY:  120,
	OffsetY: -28,
	AnchorX: 0.5,
	AnchorY: 1,
	Visible: true,
	View: func(cx *core.Scope) core.View {
		return core.View{Children: []core.Node{core.Text{Content: "铁匠"}}}
	},
})

// 每帧相机更新后同步：
proj := gameui.NewCameraViewportProjection(cam.X, cam.Y, cam.Zoom, 1280, 720, vp)
overlay.Sync(proj)
```

在 `core.Stack` 中将 `overlay.View(cx)` 叠放在游戏 `Canvas` 之上即可。投射到 `ScreenBounds` 之外的锚点会自动隐藏，位置通过 `SetWorldPosition` 与 `Sync` 更新而无需重建外层视图树。

## 界面屏幕文件（`*.screen.yaml`）

可将 HUD 与菜单编写为带版本号的纯文本 YAML 文件（`*.screen.yaml`，已发布 Schema 为 `https://nsgo.games/schemas/screen.v1.json` 与 `https://nsgo.games/schemas/screen.v2.json`），而不必在 Go 代码中手写所有控件。`ParseScreen`、`LoadScreenFS` 与 `EncodeScreen` 会拒绝未知字段、重复的节点 ID 或焦点顺序、YAML 锚点/别名以及不支持的版本号，并以规范的 2 空格缩进 YAML 无损往返。

屏幕文件声明 `designWidth` × `designHeight` 设计画布尺寸（例如 `640 × 360`）、可选的 `scaleMode`（`fit`、`fill`、`stretch`、`integer`、`expand`）、可选的 `orientation`（默认为 `any`，也可设为 `landscape` 或 `portrait`）以及节点树（`vbox`、`hbox`、`grid`、`flow`、`aspect_box`、`scroll`、`tabs`、`split_container`、`label`、`button`、`rich_label`、`sprite_row`、`image`、`color_rect`、`touch_stick`、`touch_button`、`container`、`image_progress`、`prompt`、`action_bar`、`text_field`、`progress_bar`、`slider`、`spin_box`、`color_button`、`toggle`、`list`、`custom`、`viewport3d`）：

- **锚点与安全区**：通过 `anchor` 指定九宫格锚点（`top_left`、`top_center`、`top_right`、`center_left`、`center`、`center_right`、`bottom_left`、`bottom_center`、`bottom_right`）或 `fill`，通过 `offset`（右侧/底部锚点的正值向内缩进）设置偏移，并用 `safeArea` 控制是否保持在安全区内（非 `fill` 默认为 `true`，`fill` 默认为 `false`）。
- **尺寸与本地化文本**：在 `textKey` 中存放本地化键而非字面文本，在 `label` 与 `button` 节点上使用 `sizeMode: fixed` 搭配 `width` 或 `sizeMode: fit_text` 随翻译文本自适应宽度，并按节点类型支持的属性（见下表）设置样式。
- **焦点顺序、触控热区与设备类别**：在 `button`、`rich_label`、`touch_button`、`text_field`、`slider`、`toggle`、`scroll`、`tabs` 与 `viewport3d` 上使用从 1 开始的 `focusOrder` 声明键盘/手柄焦点遍历顺序，在 `button`、`touch_stick`、`touch_button`、`slider` 与 `toggle` 上使用 `touchHitSize` 设置扩展触控热区，并使用 `deviceClasses`（`phone`、`tablet`、`desktop`、`ultrawide`）按设备类别条件显示控件。嵌套节点的 `deviceClasses` 会与父节点取交集，且必须与父节点至少有一个重叠的设备类别；`ParseScreen` 与 `ValidateScreen` 会拒绝无交集的嵌套设备类别以及各节点类型不支持的字段。
- **容器、滚动裁剪与选项卡**：`grid` 按 `columns` 与 `hSpacing`/`vSpacing`（或 `spacing`）排布 `children`；`flow` 沿 `direction`（`horizontal` 或 `vertical`）按 `spacing`、`lineSpacing` 和 `justify`（`start`、`center`、`end`、`space_between`）自动换行/换列排布 `children`；`aspect_box` 按 `stretch`（`fit`、`cover`、`width_controls_height`、`height_controls_width`）为单个 `child` 保持宽高比 `ratio`；`scroll` 沿 `vertical`/`horizontal` 方向裁剪并滚动单个 `child`，支持 `inertia` 与 `scrollbarVisible`（`auto`、`always`、`never`）；`tabs` 使用 `tabHeight`、`tabSpacing`、`spacing` 与初始 `selected` 排布带标签的 `tabs`（`textKey` + `child`）。macOS 实机截图：[包含 `aspect_box`、`scroll` 与 `grid` 的装备选项卡](../../screenshots/gameui-containers/before.png)、[切换至自动换行 `flow` 标签的构建选项卡](../../screenshots/gameui-containers/after.png)。
- **图像、宽高比模式、九宫格面板与着色**：`image` 节点绘制 `sprite`（及可选的图集帧 `spriteFrame`），支持 `scale: simple`（默认拉伸）、`scale: nine_slice`（按 `ScreenBuildOptions.SpriteInsets` 提供的边距保持四角不缩放，通常来自 `sprite.Atlas.Slices`）、`scale: tile`（按原始尺寸平铺并裁切末尾行列）、`scale: keep_aspect`（保持宽高比等比缩放并左上对齐）、`scale: keep_aspect_centered`（保持宽高比居中缩放）以及 `scale: keep_aspect_covered`（保持宽高比铺满并裁剪至边界内）。在 `image` 上设置 `background`（或在 Go 中设置 `Image.Color != 0`）会对所有缩放模式的纹理绘制执行乘法着色。源 PNG 可在旁的 `*.import.yaml` 伴随文件中声明 `image.nineSlice`（见[资源文档](assets.md#九宫格图像)），或直接由 Aseprite 导出 `meta.slices`，两者以相同方式加载到 `sprite.Atlas.Slices`。以下 macOS 截图展示了将 48×48 装饰面板在平铺背景上缩放至 460×210 的对比：[修改前（`scale: simple`）](../../screenshots/nine-slice/before.png)、[修改后（`scale: nine_slice`）](../../screenshots/nine-slice/after.png)。
- **图像填充进度条**：`image_progress` 节点将 `under`、`progress`、`over` 三个图像路径叠加为 `ImageProgress`，支持 `fill`（`left_to_right`、`right_to_left`、`top_to_bottom`、`bottom_to_top`、`center_h`、`center_v`、`clockwise`、`counter_clockwise`）、径向填充的 `startAngle` 与 `span`，以及初始量程 `min`/`max`/`value`。游戏代码在运行时更新控件的 `Value`。

#### 各节点类型支持的字段

画布节点均支持 `id`、`type`、`anchor`、`offset`、`safeArea`、`width`、`height` 与 `deviceClasses`。除 `image_progress` 与 `rich_label` 外，画布节点也支持 `background`，用于填充盒容器、容器、标签、按钮、纯色矩形、回退图标/图像或摇杆底环。下表列出各类型额外支持的字段。

| 节点类型 | 额外支持的字段 |
| --- | --- |
| `vbox`、`hbox` | `children`、`padding`、`spacing`、`cornerRadius`、`clipContents`、`material`、`backdrop` |
| `grid` | `children`、`columns`、`padding`、`spacing`、`hSpacing`、`vSpacing`、`cornerRadius`、`clipContents`、`backdrop` |
| `flow` | `children`、`direction`、`padding`、`spacing`、`lineSpacing`、`justify`、`cornerRadius`、`clipContents`、`backdrop` |
| `aspect_box` | `child`、`ratio`、`stretch`、`padding`、`cornerRadius`、`backdrop` |
| `scroll` | `child`、`vertical`、`horizontal`、`inertia`、`scrollbarVisible`、`padding`、`cornerRadius`、`focusOrder`、`backdrop` |
| `tabs` | `tabs`（`{ textKey, child }`）、`tabHeight`、`tabSpacing`、`selected`、`padding`、`spacing`、`cornerRadius`、`focusOrder`、`backdrop` |
| `split_container` | `children`（最多 2 个）、`direction`（`horizontal`/`vertical`）、`splitRatio`、`minFirst`、`minSecond`、`grabberWidth`、`draggable`、`collapsed`、`clipContents`、`padding`、`cornerRadius`、`focusOrder`、`backdrop` |
| `container` | `children`、`cornerRadius`、`clipContents`、`material`、`backdrop` |
| `label` | `sizeMode`、`padding`、`textKey`、`fontSize`、`textColor`、`cornerRadius` |
| `button` | `sizeMode`、`padding`、`textKey`、`fontSize`、`textColor`、`cornerRadius`、`focusOrder`、`touchHitSize`、`material`、`backdrop` |
| `color_button` | `textKey`、`showAlpha`、`showHex`、`padding`、`fontSize`、`textColor`、`cornerRadius`、`focusOrder`、`touchHitSize`、`backdrop` |
| `rich_label` | `textKey`、`fontSize`、`textColor`、`focusOrder` |
| `sprite_row` | `spacing`、`sprite`、`spriteFrame`、`spriteCount` |
| `image` | `sprite`、`spriteFrame`、`scale`、`material` |
| `color_rect` | `cornerRadius`、`material`、`backdrop` |
| `touch_stick` | `touchHitSize`、`textColor`（摇杆旋钮颜色） |
| `touch_button` | `textKey`、`fontSize`、`textColor`、`focusOrder`、`touchHitSize` |
| `progress_bar` | `textKey`、`min`、`max`、`value`、`fillColor`、`fontSize`、`textColor`、`material` |
| `spin_box` | `min`、`max`、`value`、`step`、`precision`、`prefix`、`suffix`、`editable`、`padding`、`fontSize`、`textColor`、`cornerRadius`、`focusOrder`、`backdrop` |
| `image_progress` | `under`、`progress`、`over`、`fill`、`startAngle`、`span`、`min`、`max`、`value`、`material` |
| `prompt` | `action`、`label`、`padding`、`spacing`、`fontSize`、`textColor`、`cornerRadius` |
| `action_bar` | `actions`、`padding`、`spacing`、`fontSize`、`textColor`、`cornerRadius` |
| `text_field` | `placeholderKey`、`maxLength`、`keyboard`、`secret`、`onSubmit`、`padding`、`fontSize`、`textColor`、`cornerRadius`、`focusOrder` |
| `custom` | `kind`（必填）、`focusOrder` |
| `viewport3d` | `scene`、`camera`（`preset`：`custom`、`turntable`、`minimap`，或使用场景自带相机的 `scene`；`target`、`distance`、`minDistance`、`maxDistance`、`yaw`、`pitch`、`fov`、`orthoHeight`、`near`、`far`、`autoRotateSpeed`）、`renderMode`（`auto`、`gpu`、`software`）、`updateMode`（`on_demand`、`always`）、`refreshRate`、`interaction`（`none`、`turntable`、`orbit`）、`transparentBackground`、`msaa`（`0`、`1`、`2`、`4`）、`cornerRadius`、`focusOrder` |

运行时调用 `BuildScreen` 将屏幕文件构建为 `gameui.Root` 与 `SpatialNavigator`：

```go
doc, err := gameui.LoadScreenFS(assetsFS, "screens/hud.screen.yaml")
if err != nil {
	return err
}

phone := gameui.ReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight)[0]
screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
	SafeArea:       phone.SafeArea,
	DeviceClass:    phone.Class,
	ViewportWidth:  phone.Width,
	ViewportHeight: phone.Height,
	Catalog:        catalog,
	Locale:         "zh",
	OnClick: map[string]func(){
		"pause_button": openPauseMenu,
		"jump":         triggerJump,
	},
})
```

在 `Canvas.Draw` 中调用 `screen.Draw(d, bounds)`，并可通过 `screen.ApplyCatalog(catalog, locale)` 动态切换语言、通过 `screen.SetSafeArea(insets)` 更新安全区边距、通过 `screen.SetDeviceClass(class)` 切换设备类别过滤。使用 `screen.SetHidden(id, hidden)` 记录应用控制的可见性，即使节点当前被 `deviceClasses` 过滤也会保留。设备类别过滤与控件的 `Hidden` 字段分开保存，因此应用控制的可见性不会在切换设备类别时丢失。直接写入受限控件的 `Hidden` 字段会在节点匹配当前设备类别时被记录。节点被过滤时请使用 `SetHidden` 写入可见性。

`BuildScreen` 会校验 `ScreenBuildOptions.OnClick`（`button` 与 `touch_button` 节点 ID）、`OnChange`（`slider` 节点 ID）、`OnToggle`（`toggle` 节点 ID）、`OnLink`（`rich_label` 节点 ID）和 `OnSubmit`（`text_field` 的 `onSubmit` 回调 ID 或节点 ID）中的每个键。若键未匹配任何节点，或指向不支持该回调的节点类型，`BuildScreen` 会返回列出合法 ID 的 `*loaderr.Error`，而不再静默忽略。需要在多个屏幕间刻意共用同一张回调映射时，可将 `ScreenBuildOptions.IgnoreUnknownCallbacks` 设为 `true`。对于 `type: custom` 节点，请通过 `ScreenBuildOptions.Custom` 按 `kind` 传入构造函数；`BuildScreen` 会以 `*loaderr.Error` 拒绝未注册的 `kind`（同时 `CheckScreen` / `game check` 在传入 `ScreenCheckOptions.Custom`、`assetcheck.Options.Custom` 或 `editorcmd.Options.Custom` 时也会报告 `IssueUnknownCustomKind`）。对于声明了自定义 `shader` 的 `material` 节点，可通过 `ScreenBuildOptions.Shaders` 解析着色器程序，并在运行时通过 `BuiltScreen.Material(id)` 读取或驱动 uniform。

### 带类型的屏幕绑定（`game generate screen`）

可以从 `*.screen.yaml` 生成带类型的 Go 绑定代码，让节点改名或类型变更在编译期报错，而不再依赖运行期字符串查找：

```sh
go tool game generate screen screens/hud.screen.yaml
```

该命令会在项目包目录写出 `hud_screen_gen.go`，顶部带 `// Code generated by game generate screen; DO NOT EDIT.` 与 `// Source: screens/hud.screen.yaml` 注释头，包含：

- `<Name>Screen` 结构体（如 `HUDScreen`），内嵌 `*gameui.BuiltScreen`，并按文档顺序为每个画布节点生成对应的强类型指针字段（如 `pause_button` 生成 `PauseButton *gameui.Button`，`jump` 生成 `Jump *gameui.TouchButton`，`hint` 生成 `Hint *gameui.Label`）。
- `<Name>Callbacks` 结构体（如 `HUDCallbacks`），为每个 `button` / `touch_button` 生成 `func()` 字段，为每个 `slider` 生成 `func(float32)` 字段，为每个 `toggle` 生成 `func(bool)` 字段，为每个去重后的 `text_field` 提交回调 ID 生成 `func(string)` 字段。
- `Build<Name>Screen(doc *gameui.ScreenDoc, opts gameui.ScreenBuildOptions, cb <Name>Callbacks) (*<Name>Screen, error)` 辅助函数，将非空回调合并进 `opts` 的副本，调用 `gameui.BuildScreen`，并绑定每个强类型控件字段。

字段名按确定性规则从节点与回调 ID 推导；若两个 ID 映射到同一个 Go 字段名（或与内嵌字段 `BuiltScreen` 冲突），命令会拒绝生成。对未修改的屏幕文件重复生成会得到逐字节一致的输出，`game check` 也会报告与源 `*.screen.yaml` 不再同步的过期生成文件。

### 屏幕文件中的声明式数据绑定

屏幕节点可以直接跟随已注册的游戏值，不需要每帧轮询。在 `bind` 中为节点支持的属性填写点号路径：

```yaml
- id: score
  type: label
  bind: {text: player.score}
- id: hearts
  type: sprite_row
  bind: {count: player.hearts}
```

构建屏幕前使用 `gameui.NewBindings` 注册值，再将注册表传给 `ScreenBuildOptions.Bindings`。`BuildScreen` 会在构建屏幕时应用每个绑定值，并在该路径每次调用 `Set` 或 `Func` 后再次应用，函数源会先求值。`text` 接受任意值并用 `fmt.Sprint` 格式化；`visible`、`enabled` 和 `state` 接受 `bool`，`count` 接受整数，`value` 接受数字，类型不符的值不会改变控件。`visible` 绑定与 `BuiltScreen.SetHidden` 一样保留 `deviceClasses` 的过滤效果。`ValidateBindings` 会以节点 ID 和属性报告未注册路径，`BuiltScreen.Dispose` 会释放屏幕持有的订阅。

### 屏幕文件中的重连浮层

声明一个顶层 `controller_reconnect` 节点来配置原生[重连面板](#手柄重连面板)。该节点支持 `id`、`type` 以及下例中的三个可选字段。

```yaml
version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lost_controller
    type: controller_reconnect
    titleKey: controller.disconnected
    messageKey: controller.reconnect
    promptAction: reconnect
```

照常构建屏幕的画布控件。在要覆盖的视图内，将以下节点放在游戏画布和 HUD 之后。

```go
reconnectPanel := doc.ControllerReconnectPanel(gameui.ScreenReconnectOptions{
    Visible: waiting.Get,
    Text:    func(key string) string { return catalog.T(language.Get(), key) },
    Prompt:  func(action string) input.Prompt { return prompts.PromptFor(action, devices) },
})
```

`titleKey` 和 `messageKey` 指定本地化文案，省略时使用面板默认的英文标题和消息。`promptAction` 按动作查找提示表条目。游戏继续采样输入，并根据恢复策略更新 `waiting`。

### 输入绑定提示

`prompt` 显示一个输入动作的当前绑定，并可用 `label` 指定本地化说明的键。`action_bar` 按 `actions` 的声明顺序横向显示当前屏幕的输入提示，每项附有动作名。为不同屏幕分别声明要显示的动作。

构建屏幕时，将游戏正在使用的 `*input.Actions`、`*input.DeviceTracker` 和配置了字形集的 `*input.PromptTable` 分别传给 `ScreenBuildOptions.Actions`、`DeviceTracker` 和 `Prompts`。每次布局或绘制都会重新读取设备、绑定和输入上下文。省略 `DeviceTracker` 时使用键盘。`PromptSprites` 可将字形的 `Icon` 键解析为图像与源矩形。若图标无法解析，则显示提示文字或字形文本。[占位资源包](placeholder.md)随附 CC0 字形集和对应的图集。

完整的屏幕文件示例见[文件格式](formats.md#游戏界面hud-与菜单屏幕)。在 macOS 上运行平台跳跃模板时，把跳跃改绑到 K 键后，提示显示 K。激活 PlayStation 手柄输入后，提示换成交叉键图标。[原 HUD](../../screenshots/input-prompts/before.png)、[键盘 K](../../screenshots/input-prompts/keyboard-k.png)、[PlayStation 交叉键](../../screenshots/input-prompts/playstation-cross.png)。

### 屏幕动画与单节点变换

每个 `gameui` 控件都带有 `Transform`（`X`、`Y`、`ScaleX`、`ScaleY`、`Rotation`、`Alpha`、`Pivot`）。`Root.Draw` 会围绕归一化锚点 `Pivot`（默认为中心 `(0.5, 0.5)`）应用平移、旋转与缩放，并将 `Alpha` 沿嵌套子树相乘；`Root.HitTest` 与指针处理器会对嵌套变换栈求逆，因此旋转、缩放和平移后的按钮、滑块、列表和文本框依然能准确命中。

`*.screen.yaml` 中的画布节点支持初始 `alpha`、`scaleX`、`scaleY`、`rotation` 与 `pivot`（`x`、`y`），屏幕文件可在 `animations` 下声明具名 `*.animation.yaml` 片段：

```yaml
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: card
    type: vbox
    anchor: center
    width: 340
    height: 156
    pivot:
      x: 0.5
      "y": 0.5
```

使用 `animclip.ScreenAnimations(lib)` 加载并绑定屏幕片段（或通过 `animclip.NewPlayerProps(clip, animclip.ScreenProperties(), animclip.BindScreen(screen))` 手动绑定），调用 `screen.Play("reward_in")` 播放、在每个固定步长调用 `screen.Update(dt)` 推进，并在 `screen.OnEvent` 中处理音效或玩法事件：

```go
screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
	Animations: animclip.ScreenAnimations(lib),
	OnEvent: func(name string) {
		if name == "fanfare" {
			mixer.Play(fanfareSound)
		}
	},
})
screen.Play("reward_in")
// 在 gameloop.Loop.Update 中：
screen.Update(dt)
```

屏幕节点轨道支持 `x`、`y`、`scaleX`、`scaleY`、`rotation`、`alpha` 和 `visible` 属性，关键帧可使用 `resource.Interp` 上的任意具名缓动（`sine`、`quad`、`cubic`、`expo`、`back`、`bounce`、`elastic` 与 `_in`、`_out`、`_in_out` 组合）。奖励弹窗入场途中与落定后的实机截图对比：[入场中](../../screenshots/screen-animations/before.png)、[落定后](../../screenshots/screen-animations/after.png)。

### 可复用界面片段（版本 2）

`version: 2` 屏幕文件（`https://nsgo.games/schemas/screen.v2.json`）可在节点上用 `screen:` 替代 `type:` 来实例化其他任意 `*.screen.yaml` 文件，并通过 `overrides:` 为该片段内部节点覆写视觉、尺寸、文本、精灵、颜色、变换或 `deviceClasses` 等字段。结构字段（`id`、`type`、`screen`、`overrides`、`children`）不能出现在 `overrides:` 中。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: title
designWidth: 640
designHeight: 360
nodes:
  - id: menu
    type: vbox
    anchor: center
    spacing: 12
    children:
      - id: play
        screen: screens/parts/big_button.screen.yaml
        overrides:
          frame:
            width: 180
          label:
            textKey: menu.play
            background: '#2d6a4f'
      - id: quit
        screen: screens/parts/big_button.screen.yaml
        overrides:
          label:
            textKey: menu.quit
            focusOrder: 2
```

作者编写的节点 ID 不能包含 `/`。调用 `ResolveScreen(doc, fsys)` 展开 ID 为 `play` 的片段实例时，片段内所有节点都会获得带前缀的 ID（如 `play/frame`、`play/label`，嵌套实例递归形成 `<outer>/<inner>/<leaf>`）。`BuildScreen` 与 `CheckScreen` 作用于展开后的副本，`BuiltScreen.Nodes`、`BuiltScreen.Widget`、`ScreenBuildOptions.OnClick` 以及 `animations:` 轨道均按完整的带前缀 ID 引用实例节点。对尚未展开的屏幕调用 `BuildScreen` 会返回 `ErrUnresolvedScreen`；`EncodeScreen` 按作者编写的引用与覆写原样写回，不会展平文件。

```go
raw, err := gameui.LoadScreenFS(assetsFS, "screens/title.screen.yaml")
if err != nil {
	return err
}
resolved, err := gameui.ResolveScreen(raw, assetsFS)
if err != nil {
	return err
}
menuScreen, err := gameui.BuildScreen(resolved, gameui.ScreenBuildOptions{
	Catalog: catalog,
	Locale:  "en",
	OnClick: map[string]func(){
		"play/label": startGame,
		"quit/label": quitGame,
	},
})
```

在编辑器的 HUD 布局视图中，实例节点带锁标显示为只读结构，而每个实例的属性覆写可直接编辑并实时刷新四种参考设备预览，同时不修改共享片段文件：[修改覆写前](../../screenshots/screen-fragments/before.png)、[修改覆写后](../../screenshots/screen-fragments/after.png)。

### 具名节点状态

`*.screen.yaml` 中的任意画布节点都可以声明具名 `states` 状态组。每个状态组定义必填的 `default` 初始状态、可选的 `transition` 过渡动画片段名（需声明在顶层 `animations` 中），以及将每个状态值映射到该节点子树内（含声明节点自身）按节点 ID 覆盖字段的 `values`：

```yaml
- id: mail_row
  type: hbox
  states:
    read:
      default: unread
      transition: mail_read
      values:
        unread: {}
        read:
          dot: {visible: false}
          title: {textColor: "#8a8a8a"}
    reward:
      default: unclaimed
      values:
        unclaimed:
          claimed_tag: {visible: false}
        claimed:
          claim_button: {visible: false}
          claimed_tag: {visible: true}
```

可覆盖字段限定为 `visible`、`textKey`、`textColor`、`background`、`variation`、`sprite`、`spriteFrame`、`offset`、`width` 和 `height`；加载时会拒绝未知字段、指向声明节点子树之外的节点 ID、目标节点类型不支持的字段，以及两个不同状态组同时覆盖同一节点的同一字段。不同状态组独立组合，且 `visible` 覆盖绝不会显示被 `SetDeviceClass` 过滤隐藏的节点。

运行时通过 `BuiltScreen.SetState(nodeID, set, value)` 切换状态，通过 `BuiltScreen.State(nodeID, set)` 查询当前激活值。当状态组声明了已注册的 `transition` 片段且状态值发生变化时，`SetState` 会通过 `Play` 播放该片段；否则立即切换，并将新状态未覆盖的字段恢复为节点基础定义：

```go
if err := screen.SetState("mail_row", "read", "read"); err != nil {
	// 处理未知节点、状态组或状态值
}
if screen.State("mail_row", "read") == "read" {
	_ = screen.SetState("mail_row", "reward", "claimed")
}
```

编辑器的 HUD 与菜单布局视图会在当前界面声明 `states` 时显示状态选择栏，支持在四个参考设备画框中实时预览不同状态组合。邮件行在 `read=unread` / `reward=unclaimed` 与 `read=read` / `reward=claimed` 两种状态下的实机截图对比：[切换前](../../screenshots/screen-states/before.png)、[切换后](../../screenshots/screen-states/after.png)。

### 主题与变体

屏幕在 `theme` 中写明绘制所用的主题，即项目相对的 `*.theme.yaml` 路径；任意支持样式的控件或容器节点（`label`、`rich_label`、`button`、`toggle`、`slider`、`list`、`progress_bar`、`text_field`、`vbox`、`hbox`、`grid`、`flow`、`aspect_box`、`scroll`、`tabs`、`container`）都可以在 `variation` 中写明该主题的一个变体。片段的 `overrides` 和具名状态也可以改变节点的 `variation`：

```yaml
version: 1
theme: themes/forest.theme.yaml
nodes:
  - id: title
    type: label
    textKey: pause.title
    variation: title
  - id: quit
    type: button
    textKey: pause.quit
    variation: danger_button
```

`BuildScreen` 通过 `ScreenBuildOptions.Themes` 加载主题，返回的主题取代 `ScreenBuildOptions.Theme`；`resource.ScreenThemes(lib, nil, images)` 从 `resource.Library` 加载主题，叠加在 `DefaultScreenFontSize` 字号的 `DefaultTheme` 之上，并接入 `Theme.WithReload`，因此新构建的屏幕和已构建的屏幕都会在 `lib.Reload` 推进 `lib.Revision()` 时自动切换新外观（自定义 `Themes` 加载器也可调用 `BuiltScreen.ReloadTheme()` 手动刷新）。未设置 `Themes` 时不加载该字段。实例化的片段和列表项使用实例化它们的屏幕的主题。与 Go 中构建的控件一样，节点自己的 `textColor` 和 `background` 仍优先于样式。

### 静态检查（`game check`）与安全重构（`tooling/refs`、`game mv`）

`game check`（及 `gameui.CheckScreen`）会在默认状态及每个非默认具名节点状态下检查项目中的所有 `*.screen.yaml` 文件，并按文件、行号和节点 ID 报告以下问题：

- 手机和平板上的触控热区小于 `44 pt`；
- 本地化文本（含全角中文字符宽度）在参考尺寸——横屏 `Phone 19.5:9 (notch)`、`Tablet 4:3`、`Desktop 16:9`、`Ultrawide 21:9`（`ReferenceDevicesFor`）以及竖屏 `Phone 9:19.5 (portrait)`、`Phone 9:19.5 (mobile browser)`（`PortraitReferenceDevicesFor`）——下超出固定框或安全区，包括仅在非默认状态下出现的溢出；
- 可见节点的布局边界超出设备视口安全区（`IssueOutsideSafeArea`，按设备分别报告，忽略 `anchor: fill` 且 `safeArea: false` 的满屏背景和透传分组容器）；仅横屏界面可声明 `orientation: landscape`（仅竖屏可声明 `orientation: portrait`，也可通过 `ScreenCheckOptions.Orientation` 覆盖）来限定检查方向；
- `textKey`、`placeholderKey`、`titleKey`、`messageKey` 或 `prompt.label` 在项目的任意语言字符串表中缺失（含状态覆盖中的 `textKey`）；
- 文本与其填充背景的 WCAG 对比度低于 `4.5:1`（当节点或 `Theme.TextEffects` 设置了 `outline` 与 `outlineColor` 时，改为按描边颜色计算对比度），填充和文字颜色取自屏幕主题的样式（含带主题样式的容器面板填充），带样式的交互控件除常态外还检查悬停和按下时的外观；
- `theme` 文件缺失、其中样式框引用的图片缺失，以及 `variation` 不在主题中、是控件类型名或扩展了与节点不同的控件类型（没有 `theme` 的屏幕，其变体在实例化它的带主题屏幕中检查）；
- 引用的 `sprite` 图片或图集帧缺失（含状态覆盖中的 `sprite` 与 `spriteFrame`）；
- `scale: nine_slice` 的 `image` 节点引用了没有 `meta.slices` 的图集帧（或缺少有效 `image.nineSlice` 伴随文件的普通 PNG）；
- `prompt` 或 `action_bar` 引用了项目 `game.yaml` 的 `input.actions` 中未声明的动作；
- `image_progress` 节点引用的 `under`、`progress` 或 `over` 图片缺失；
- `animations` 引用的片段文件缺失、轨道目标为空或指向不存在的屏幕节点 ID、使用了未知屏幕属性，或关键帧数值越界；
- 片段 `screen:` 循环引用、片段文件缺失、`overrides:` 指向不存在的节点 ID，或覆写字段不被目标节点类型支持；
- 由 `game generate screen` 生成的屏幕绑定 Go 文件与其源 `*.screen.yaml` 缺失或不同步。

`tooling/refs` 与 `game mv` 会追踪 `*.screen.yaml` 中的 `screen:` 片段路径、`theme` 路径及其样式框的图片路径、`animations` 片段路径、`sprite` 路径（含状态覆盖）、`image_progress` 图层路径和本地化键（含状态覆盖中的 `textKey`，以及 `placeholderKey`、`titleKey`、`messageKey` 和 `prompt.label`），并覆盖 `overrides:` 中的条目。`game mv screens/parts/big_button.screen.yaml screens/ui/big_button.screen.yaml` 会原地更新 `screen:` 引用，`game mv anims/reward_in.animation.yaml anims/ui/reward_in.animation.yaml` 会原地更新 `animations:`，`game mv art/heart.png art/ui/heart.png` 会原地更新 `sprite:`，而 `game mv -text-key hud.hint.lever hud.tip.lever` 会同步重命名所有 `*.screen.yaml`（含片段覆写）与 YAML 本地化字符串表中的键。

## 文本效果

`Label`、`Button`、`Toggle`、`Slider`、`ProgressBar`、`List`、`TouchButton`、`TextField` 与 `TextArea` 均接受 `Effects`（`text.TextEffects`），`Theme.TextEffects` 则提供所有文本控件共同继承的默认效果。`TextDrawParams.Effects` 会将合并后的效果传给自定义 `TextDrawer` 钩子；默认渲染器通过 `text.DrawPlatform` 绘制描边、投影（含可选模糊）、下划线和删除线。

在 `*.screen.yaml` 中，文本节点（`label`、`button`、`touch_button`、`prompt`、`action_bar`、`text_field`）支持 `outline`、`outlineColor`、`shadow`（`x`、`y`）、`shadowColor`、`shadowBlur`、`underline` 与 `strike`。若多个标签需要共享同一套字体、字号、颜色与效果，可使用 `type: labelStyle` 资源（[resource](resources.md#labelstyle)）。

明亮背景上的 HUD 在添加文字描边与投影前后的对比：[添加前](../../screenshots/text-effects/before.png)、[添加后](../../screenshots/text-effects/after.png)。

## 多行标签、自动换行、省略号与真实文本测量

`Label` 与 `Button` 支持 `Wrap`（`text.WrapNone`、`text.WrapWord`、`text.WrapWordSmart`、`text.WrapArbitrary`）、`Overrun`（`text.OverrunClip`、`text.OverrunEllipsis`、`text.OverrunWordEllipsis`）和 `MaxLines`（`> 0` 限制最大可见行数）。`Wrap` 保持零值（`text.WrapDefault`）时维持单行行为；启用换行模式后会调用 `pkg/text` 的 Unicode UAX #14 断行器（含中日韩禁则与东南亚音节断行），并在 `Panel` 和 `VBox` 容器中按换行后的实际行数计算控件高度。`Label.LetterSpacing` 在相邻字符之间增加点数（随 `TextScale` 与 `FitToBox` 缩放），`Label.LineHeightScale` 按倍数放大行高；二者都通过 `TextDrawParams` 传给自定义 `TextDrawer`，并可由 [labelStyle](resources.md#labelstyle) 设置。

布局不再使用固定的单字符宽度估算，而是测量真实文本：`Root.Draw` 通过 `core.Drawing.MeasureText` 与 `core.Drawing.TextMetrics` 测量平台字体；使用位图或 SDF 字体的游戏可将 `BitmapFontMeasurer`、`SDFFontMeasurer` 或 `DrawingTextMeasurer` 配入 `Theme.TextMeasurer`。测量结果按字符串、字体、宽度与换行/溢出参数缓存在 `Root` 上，跨帧复用。

在 `*.screen.yaml`（v1 与 v2，含片段 `overrides:`）中，`label` 与 `button` 节点支持 `wrap`（`none`、`word`、`word_smart`、`arbitrary`）、`overrun`（`clip`、`ellipsis`、`word_ellipsis`）和 `maxLines`。`CheckScreen` 与 `go tool game check` 会按所有项目语言和参考设备尺寸检查换行结果：

- 在盒子与 `maxLines` 内正常换行容纳的文本直接通过，不报任何诊断。
- 任意语言中被 `overrun` 截断的文本输出**警告**（`IssueTextOverrun`、`SeverityWarning`，记录在 `assetcheck.Report.Warnings` 中，不令 `game check` 失败）。
- 未配置 `overrun` 而超出宽度、`maxLines` 或固定 `height` 的文本输出**错误**（`IssueTextOverflow`、`SeverityError`）。

macOS CoreText 渲染的德语对话框（[修改前](../../screenshots/text-wrapping/german-before.png)、[修改后](../../screenshots/text-wrapping/german-after.png)）与日语对话框（[修改前](../../screenshots/text-wrapping/japanese-before.png)、[修改后](../../screenshots/text-wrapping/japanese-after.png)）。

## 文本缩放（`TextScale`）

`Theme.TextScale` 与 `Root.TextScale` 在布局和绘制时放大所有控件的字号：主题的默认 `Font`，以及控件自己的 `Font.Size`（包括 screen 文件里的 `fontSize`）。label、button、toggle、slider、progress bar、list 和 touch button 会随之变大并重新测量，而显式设置的控件尺寸和触控区域保持不变。缩放比例限制在 `MinTextScale`–`MaxTextScale`（1–2）之间；设置了 `Root.TextScale` 时它取代主题的值，`Root.SetTextScale` 会保存并返回限制后的值。`BuiltScreen` 通过 `built.Root.SetTextScale` 设置缩放。

`ScreenCheckOptions.TextScale` 表示游戏支持的最大缩放比例。`CheckScreen` 会在该比例和主题自身的比例下各布局一次，只在较大比例下出现的 `text_overflow` 会在消息里注明比例（`at text scale 200%`）。

当游戏在输入提示没有图标时使用可读的绑定文本，请传入 `ScreenCheckOptions.PromptFallback`，为每个动作返回绑定前缀，例如 `"[Space] "`。检查器会在测量没有图标的提示时计入此前缀；如果该动作在运行时总能解析出图标，则返回空字符串。

设置菜单把玩家的 `TextScale` 设置应用到自身主题字体上，使用经过校验的完整 `save.MinCaptionScale`–`save.MaxCaptionScale` 范围（`0.5`–`3.0`），包含 200% 和 300% 两档。其他根节点仍需把 `Root.TextScale` 或 `Theme.TextScale` 接到同一个设置，并让 `ScreenCheckOptions.TextScale` 与这些根节点支持的最大比例保持一致。

## 自定义控件

游戏可以实现 `CustomWidget`（`Measure` 和 `Draw`）并将其放入 `gameui.Custom`，从而在不复制 `gameui` 的前提下参与测量、布局、绘制、焦点顺序、指针输入、导航与命中测试。`Custom` 携带公共的布局与导航字段（`Width`、`Height`、`MinWidth`、`MinHeight`、`Flex`、`Align`、`Hidden`、`Disabled`、`FocusOrder`、`Nav`、`Transform`、`OnContextMenu`），并通过类型断言检测 `Impl` 上可选的扩展接口：

- **`Focusable`（`Focusable() bool`）**：覆盖控件是否参与焦点与命中测试（未实现 `Focusable` 的 `Custom` 在可见、未禁用且 `Impl != nil` 时默认可聚焦）。
- **`PointerHandler`（`OnPointer(ev PointerEvent) bool`）**：接收以 `Custom.Bounds().Origin` 为原点的本地坐标（经过 `Viewport` 与 `Transform` 逆变换）下的 `PointerDown`、`PointerMove`、`PointerUp` 与 `PointerCancel`。在 `PointerDown` 返回 `true` 可在光标移出控件边界后继续捕获后续移动、抬起和取消事件。
- **`NavHandler`（`OnNav(a NavAction) bool`）**：在控件获得焦点时拦截 `NavLeft`、`NavRight`、`NavUp`、`NavDown`、`NavConfirm` 与 `NavBack`；返回 `true` 表示事件在控件内部消费，不再移动焦点。
- **`HitTester`（`HitTest(p core.Point) bool`）**：在 `Custom.Bounds()` 内的本地坐标上进一步细化圆形、六边形等非矩形命中测试。

对于径向菜单或六边形网格等多子控件自定义布局，`gameui.CustomContainer` 提供 `Children`、`Measure`、`Layout(b core.Bounds, children []Widget)`、`Draw`、`Padding`、`Transform` 与 `OnContextMenu`。在 `Layout` 中使用 `gameui.SetWidgetBounds` 定位每个子控件（并通过 `CustomContainer.MeasureChild` 或 `gameui.MeasureWidget` 测量子控件）；`Root` 与 `SpatialNavigator` 会自动收集并导航这些布局后的子控件。

在 `*.screen.yaml` 文件中，声明 `type: custom` 与 `kind` 字符串（以及可选的 `focusOrder`），并通过 `ScreenBuildOptions.Custom[kind]`（`func(node ScreenNodeDoc) CustomWidget`）提供构造函数。`BuildScreen` 会以 `*loaderr.Error` 拒绝未注册的 `kind`，`game generate screen` 会生成 `*gameui.Custom` 字段，`CheckScreen` / `assetcheck.Options.Custom` / `editorcmd.Options.Custom` 会在 `game check` 中标记未注册的 `kind`。

```go
slot := &gameui.Custom{Impl: &InventorySlot{Item: sword}, Width: 64, Height: 64, FocusOrder: 3}

radial := &gameui.CustomContainer{
	Width:    240,
	Height:   240,
	Children: []gameui.Widget{slotA, slotB, slotC},
	Layout: func(b core.Bounds, children []gameui.Widget) {
		for i, ch := range children {
			sz := radial.MeasureChild(ch)
			gameui.SetWidgetBounds(ch, placeOnCircle(b, i, len(children), sz))
		}
	},
}
```

## 鸣谢与关于

`Credits` 保存鸣谢/关于页面的数据：游戏标题、版本和可选的构建号，以及资源和第三方代码的 `CreditEntry` 致谢条目（名称、作者、许可证和 URL）。`Valid` 报告标题和版本是否已设置，`Sorted` 返回按名称排序的条目副本，同名条目保持原有顺序，因此每个页面列出的顺序都相同。

## 下拉与弹出菜单

`Dropdown`、`MenuButton`、`Menu`、`MenuItem` 与 `Layers.OpenMenu` 提供下拉选择器、菜单按钮和上下文菜单，完整支持键盘、手柄、指针与触控操作：

```go
res := &gameui.Dropdown{
	Label: "Resolution",
	Items: []gameui.MenuItem{
		{ID: "1280x720", Text: "1280 × 720"},
		{ID: "1920x1080", Text: "1920 × 1080"},
	},
	Selected: 1,
	OnSelect: func(id string) { applyResolution(id) },
}

menu := gameui.Menu{
	Translate: loc.T,
	Items: []gameui.MenuItem{
		{ID: "use", TextKey: "item.use", Icon: useIcon},
		{ID: "equip", TextKey: "item.equip", Check: gameui.CheckBox, Checked: equipped},
		{Separator: true},
		{ID: "drop", TextKey: "item.drop", Disabled: questItem},
		{ID: "give", TextKey: "item.give", Submenu: &giveMenu},
	},
}
layers.OpenMenu(menu, gameui.MenuAt(slot.Bounds()), func(id string) { handle(id) })
```

- **菜单项与状态指示**：`MenuItem` 支持 `Text` / `TextKey`（通过 `Menu.Translate` 或 `MenuOptions.Translate` 解析）、精灵/图像 `Icon`（含可选裁剪矩形 `IconSrc`）、勾选样式 `Check`（`CheckNone`、`CheckBox`、`CheckRadio`）与 `Checked`、`Separator` 分隔线、`Disabled` 禁用项以及嵌套 `Submenu` 子菜单。`Menu.NextEnabled` 与 `Menu.Selectable` 会跳过分隔线、禁用项以及没有 ID 或子菜单的条目；`Menu.TypeAhead` 支持按首字母不区分大小写快速跳转。
- **定位与安全区**：`Layers.OpenMenu` 可在模态层（`MenuAt`、`MenuAtPoint`、`MenuSheet`）或非模态层（`MenuOptions{Modal: false}`）上打开菜单。`PlaceMenu` 默认放在所属控件下方，靠近底边时自动翻转到上方并限制在 `SafeArea` / `SafeInsets` 内；`PlaceSubmenu` 在父项右侧展开、靠近右边时翻到左侧；`MenuSheet()`（`PlaceMenuSheet`）适合手机端，从安全区底边以底部表单方式展开（子菜单自带返回标题行）。
- **键盘、手柄、指针与触控**：打开时焦点自动进入弹出菜单，关闭时恢复到原控件。`Up`/`Down` 跳过分隔线与禁用项，`Right` 打开子菜单，`Left` 或 `Back`/`Escape`/手柄 `East` 先关闭当前子菜单、位于根菜单时再关闭整个弹窗，`Confirm`/`Enter`/`Space`/手柄 `South` 确认选中，键盘可按首字母快速定位。
- **控件与设置菜单集成**：`Dropdown` 显示当前选中项（支持可选 `Label` 和图标），并自动在其 `Root` 所属的 `Layers` 上弹出菜单（无 `Layers` 时回退到 `Root` 本地浮层）。`MenuButton` 打开附带的 `Menu` 而不改变自身按钮文字。在 `SettingsMenuConfig` 中设置 `UseDropdowns: true` 可在桌面端将 `SettingsMenu` 的视频选项行（窗口模式、分辨率、缩放模式、画质预设、帧率上限）切换为 `Dropdown` 选择器，同时保持 API 与左右键步进完全兼容。
- **任意控件的上下文菜单**：可在核心控件（`Panel`、`VBox`、`HBox`、`Label`、`Button`、`Toggle`、`Slider`、`ProgressBar`、`ImageProgress`、`List`、`Dropdown`、`MenuButton`、`Custom`）上直接设置 `OnContextMenu`，或通过 `Root.SetContextMenu(widget, fn)` 为任意控件绑定。桌面端右键（`OnContextMenu` 或 `OnMouseDown` 的 `core.MouseButtonRight`）、触控长按（`OnTouch` 配合 `Update(dt)` 静止按住达 `LongPressDuration`，默认 `DefaultLongPressDuration` = 500ms，触发后自动取消点击）以及键盘 `ContextMenu`/`Apps`/`Shift+F10` 都会从命中控件向上冒泡调用最近的处理函数。

macOS 上显示设置界面下拉框关闭与打开的对比截图（[打开前](../../screenshots/dropdown-menus/options-before.png)、[打开后](../../screenshots/dropdown-menus/options-after.png)），以及 RPG 背包网格在右键打开带图标、复选框、分隔线、禁用项和单选子菜单的物品上下文菜单前后的对比截图（[打开前](../../screenshots/dropdown-menus/context-menu-before.png)、[打开后](../../screenshots/dropdown-menus/context-menu-after.png)）。

## 网格、流式、宽高比、滚动与选项卡容器

- **`Grid` 与 `GridRects`**：`GridRects` 按固定列数和确定性间距计算行优先的单元格边界，适用于背包和徽章布局。小于 1 的列数按 1 处理，负间距按 0 处理，间距大于边界时单元格尺寸也不会为负。`Grid` 在 `GridRects` 之上支持独立的 `HSpacing`/`VSpacing`（未设时回退到 `Spacing`）、子控件设置 `Flex > 0` 时的按列/行比例分配、单元格内 `Align` 对齐、可选的 `Background`/`Border`/`CornerRadius`，以及二维空间焦点导航（`OnScreenKeyboard` 也基于它构建）。
- **`Flow`**：沿 `Direction`（`Horizontal` 横向行流或 `Vertical` 纵向列流）依次排布 `Children`，超出主轴空间时按 `Spacing`、`LineSpacing` 与 `Justify`（`JustifyStart`、`JustifyCenter`、`JustifyEnd`、`JustifySpaceBetween`）自动换行/换列，并支持在 `VBox`/`Scroll` 中按宽度计算高度。
- **`AspectBox`**：按 `Stretch` 模式（`AspectFit`、`AspectCover` 裁剪溢出、`AspectWidthControlsHeight`、`AspectHeightControlsWidth`）为单个 `Child` 维持 `Ratio`（`width / height`，默认 `1`）。
- **`Scroll`**：裁剪并沿纵向、横向或双向滚动任意单个 `Child`，支持与 `ScrollList` 共用惯性与边缘回弹物理的指针/触控拖拽、可嵌套冒泡的滚轮事件、`ScrollTo(widget)`，以及在 `SpatialNavigator` 遍历时自动保持焦点子控件可见（`ScrollbarAuto`、`ScrollbarAlways`、`ScrollbarNever`）。当可滚动的 `Child` 不包含可聚焦子控件（例如鸣谢字幕滚屏）时，`Scroll` 本身可直接聚焦并用方向键滚动。
- **`Tabs`**：将可聚焦的水平选项卡栏（`TabHeight`、`TabSpacing`、`TabButton(i)`）与各页 `Child` 组合（`SettingsMenu` 即基于它构建）。玩家可通过点击/触控、聚焦选项卡栏后按 `Confirm`、触发 `NavPrevTab`/`NavNextTab`（手柄 `LB`/`RB`、键盘 `[` / `]`），或调用 `Select`、`NextTab`、`PrevTab` 切换页面。所有非隐藏的选项卡页面都会参与布局计算，从而让 `CheckScreen` 检查每一页上的文本溢出与触控热区。

## 文本框、输入法、剪贴板与屏幕键盘

`TextField` 在 `gameui` 画布中按主题绘制单行（或设置 `Multiline: true` 时的多行）输入框，支持光标、选区高亮、占位符、按 Unicode 字符（rune）计数的 `MaxLength`、字符过滤 `Filter`（`FilterPrintable`、`FilterASCII`、`FilterDigits`、`FilterAlphanumeric` 或自定义 `func(rune) bool`）、`Secret` 密码掩码以及 `Ctrl/Cmd+Z` 撤销和 `Ctrl/Cmd+Shift+Z` 重做，并通过 `Root.AttachInput(cx)` 挂载隐藏的原生 NSGo `core.Input` 驱动底层输入。`TextArea` 复用同一套原生输入桥提供多行文本编辑。`NormalizeTextInput` 与 `KeyboardKind`（`KeyboardText`、`KeyboardNumber`、`KeyboardEmail`、`KeyboardURL`、`KeyboardASCII`）继续提供可移植的文本校验与键盘提示。

```go
name := &gameui.TextField{
	Placeholder: loc.T("new_game.name_hint"),
	MaxLength:   16,
	Keyboard:    gameui.KeyboardText,
	Secret:      false,
	Filter:      gameui.FilterPrintable,
	OnSubmit:    func(s string) { startGame(s) },
}
root := gameui.NewRoot(panel)

return core.View{
	Style: core.Style{FlexGrow: 1},
	Children: []core.Node{
		core.Canvas{
			Draw:    func(d *core.Drawing, sz core.Size) { root.Draw(d, core.Bounds{Size: sz}) },
			OnPress: func(ev core.PressEvent) { root.OnPress(ev) },
		},
		root.AttachInput(cx),
	},
}
```

- **输入法与系统键盘**：聚焦文本框时，隐藏的原生 `core.Input` 会定位到该文本框的窗口矩形（`Root.IMEBounds`），使平台输入法候选窗与系统虚拟键盘出现在正确位置；正在组合的输入法文本（`core.Composition`）会在画布中就地加下划线绘制。
- **键盘避让**：`Root.AttachInput(cx)` 监听 `cx.Env().KeyboardHeight()`，当 iOS、Android 或 Web 的系统虚拟键盘会遮挡当前聚焦文本框时，自动将画布与原生输入框同步上移（`Root.KeyboardOffset`、`Root.FieldWindowBounds`）。调用 `Root.DismissKeyboard()` 可主动收起键盘。
- **剪贴板与编辑菜单**：`Copy`、`Cut`、`Paste`、`PasteText` 与 `OpenEditMenu` 对接 NSGo 剪贴板（`cx.ReadClipboard` / `cx.SetClipboard`）和平台触控编辑菜单（`Ref.OpenEditMenu`）；`Secret` 模式以掩码绘制字符并禁止复制与剪切。
- **手柄屏幕键盘**：当 `Root.DeviceTracker` 显示当前为手柄输入且没有实体键盘（`Root.HasHardwareKeyboard` 返回 `false`，或运行在 Steam Deck / 非桌面宿主）时，在聚焦的 `TextField` 或 `TextArea` 上按 `NavConfirm` 会在模态层上打开由 `gameui.Grid` 构成的 `OnScreenKeyboard`（拦截底层输入并在关闭时恢复焦点）。`OSKLayoutForLocale` 按语言与键盘提示选择 `OSKLayoutQWERTY`、`OSKLayoutAZERTY`（法语区域）或 `OSKLayoutNumeric`（`KeyboardNumber`）。`Root.HandleGamepadButton` 将 `ButtonWest` 映射为退格、`ButtonNorth` 映射为空格、`ButtonLB`/`ButtonLeftStick` 映射为 Shift、`ButtonStart`/`ButtonRB` 映射为完成、`ButtonEast` 映射为取消。
- **Steam Deck 上的 Steam 键盘**：设置 `Root.SystemKeyboard` 后，手柄开始输入文字时会改为打开平台自己的键盘，而不是 `OnScreenKeyboard`。它收到一个 `SystemKeyboardRequest`（以字段占位文字为 `Prompt`，以及 `Text`、`MaxLength`、`Multiline`、`Secret`、`Keyboard` 和窗口坐标系中的 `Bounds`），返回 false 时回退到 `OnScreenKeyboard`。它返回的文字与键入的文字一样经过字段的过滤器和长度限制，触发 `OnChange`，设置了 `OnScreenKeyboard.SubmitOnDone` 时还会触发 `OnSubmit`；玩家取消时文字不变。`Root.SystemKeyboardOpen` 表示有字段在等待结果，等待期间再次确认不会再打开键盘。配合 `steamworks.Client.ShowTextInput`，Deck 上会打开 Steam 的模态键盘；配合 `steamworks.Client.ShowFloatingTextInput`，则会避开 `req.Bounds` 打开 Steam 的浮动键盘（按键事件直接进入字段，关闭时调用 `done("", false)`）。不在 Big Picture 中的 Steam 会拒绝两者，此时回退打开游戏内键盘：

```go
func useSteamKeyboard(root *gameui.Root, client *steamworks.Client) {
	root.SystemKeyboard = func(req gameui.SystemKeyboardRequest, done func(string, bool)) bool {
		return client.ShowTextInput(req.Prompt, req.Text, uint32(req.MaxLength), req.Multiline, req.Secret, done)
	}
}
```
- **屏幕文件**：在 `*.screen.yaml` 中声明 `type: text_field`，支持 `placeholderKey`、`maxLength`、`keyboard`、`secret`、`focusOrder` 与 `onSubmit`（通过 `ScreenBuildOptions.OnSubmit` 绑定回调 ID），并在宿主视图中挂载 `built.AttachInput(cx)`。

macOS 上角色命名界面关闭与打开手柄屏幕键盘的对比截图：[未打开屏幕键盘](../../screenshots/text-field/without-osk.png)、[已打开屏幕键盘](../../screenshots/text-field/with-osk.png)。

## 指针过滤器、提示框与拖放

每个 `gameui` 控件都提供 `PointerFilter`、`Tooltip`、`TooltipText`、`Drag` 和 `Drop` 字段：

- **指针过滤器**：`PointerFilter` 控制命中时是停止传播（`PointerStop`）、报告命中并继续向父控件、下层和游戏世界传播（`PointerPass`），还是完全忽略（`PointerIgnore`）。保留零值 `PointerDefault` 时采用控件默认值：可交互控件、带有可拖动数据的控件以及设置了显式背景或边框的 `Panel` 会拦截指针；纯布局容器和装饰性控件默认忽略指针。`EffectivePointerFilter`、`ResolvePointerFilter`、`PointerFilter.ShouldConsume` 与 `ParsePointerFilter` 用于查询和应用同一套规则。在 `*.screen.yaml` 中，每个节点都支持 `pointerFilter: stop | pass | ignore`（未知值会在解析或构建时拒绝）。
- **提示框（Tooltip）**：设置 `TooltipText` 显示带主题样式的默认文字提示框，或设置 `Tooltip`（`Text`、自定义 `Content func() Widget`、`Delay`、`Placement`、`Offset`）展示物品属性卡等自定义提示。提示框在桌面悬停和手柄聚焦达到 `DefaultTooltipDelay`（500ms）后打开，在触控上于长按后打开（并在抬手时取消按钮点击）。`TooltipFollowPointer` 在桌面端跟随指针，`TooltipAnchorWidget` 锚定在控件旁；两者在边缘会自动翻转并限制在 `Root.SafeArea` / `Root.SafeInsets` 安全区内（`PlaceTooltip`）。当 `Root` 位于 `Layers` 栈中时，打开的提示框会绘制在独立的非模态图层（`Layers.TooltipLayer`）上，不会抢占焦点，也不会阻塞下层输入。在 `*.screen.yaml` 中，每个节点都支持 `tooltipKey`，`BuildScreen` 与 `SetTextLookup` 会将其解析为 `TooltipText`，`CheckScreen` 也会校验多语言表是否缺键。
- **拖放**：为任意控件配置 `DragSource`（`Data` 或 `DataFunc`、`Slop`、`Preview`、`ReturnDuration` 及 `OnDragStart`/`OnDragComplete`/`OnDragCancel` 回调）与 `DropTarget`（`Accept`、`OnDrop`）。指针和触控拖动在移动超过 `Slop`（默认 6 pt）后激活，拖拽预览跟随指针移动，可接受的目标会收到 `WidgetState.DropHover` 状态；在目标外松手、放在拒绝目标上或按 Escape / `NavBack` 时取消并播放缓动返回动画（`Root.CancelDrag`、`Root.DragReturning`）。手柄模式下，`NavConfirm` 拾取当前聚焦的 `DragSource`，方向导航在网格与槽位之间移动预览，`NavConfirm` 放置到接受目标，`NavBack` 取消拖动而不关闭当前图层。`DragState` 与 `TooltipState` 仍可直接供自定义控制器使用。

```go
hud := &gameui.Panel{
	PointerFilter: gameui.PointerStop,
	TooltipText:   "Player HUD",
}

slot := &gameui.Custom{
	Tooltip: &gameui.Tooltip{
		Placement: gameui.TooltipAnchorWidget,
		Content:   func() gameui.Widget { return &gameui.Label{Text: "Sunblade (+18 ATK)"} },
	},
	Drag: &gameui.DragSource{
		Data:    "sword",
		Preview: func() gameui.Widget { return &gameui.Label{Text: "Sunblade"} },
	},
	Drop: &gameui.DropTarget{
		Accept: func(data any) bool { s, ok := data.(string); return ok && s == "sword" },
		OnDrop: func(data any) { _ = data },
	},
}
_ = hud
_ = slot
```

macOS 上双网格背包界面在静置状态、在非模态图层显示主题提示框以及拖动道具预览至可接受的 `DropHover` 槽位的对比截图：[静置状态](../../screenshots/gameui-pointer-dnd/before.png)、[提示框](../../screenshots/gameui-pointer-dnd/tooltip.png)、[拖拽预览](../../screenshots/gameui-pointer-dnd/after.png)。

## 富文本标签与链接

`text.ParseRich` 识别 `[link=id]...[/link]`：链接标签本身不产生文字，每个区间以 `PlainText` 中的字符（rune）偏移记录在 `RichText.Links` 里。`text.ParseRichLinks` 返回同样的区间，因此对同一段标记，偏移总是与 `ParseRich` 生成的纯文本一致，链接与颜色、字号、图标、停顿标签混用时也一样。链接嵌套在另一个链接里时，两个区间都会丢弃，文字保留。`RichLabel` 从自身的 `Markup` 解析这些链接，激活时以链接 ID 调用 `OnLink`。在屏幕文件中，`rich_label` 节点显示其 `textKey` 解析出的标记（`SetTextLookup` 会重新解析），`ScreenBuildOptions.OnLink` 按节点 ID 绑定 `func(linkID string)`。只有当标记中含有链接时该节点才可获得焦点；激活获得焦点的节点（Enter、空格或手柄确认键）会上报第一个链接的 ID，游戏代码可调用 `RichLabel.Activate(index)` 上报后面的链接。

## 无障碍语义

`AccessibleNode` 提供稳定的角色、名称、描述、值、勾选与选中状态以及隐藏标记。BuiltScreen.CanvasNodes 会把可见的标签、按钮、切换、滑块和进度条映射为 core.CanvasNode，HandleCanvasAccessibilityAction 会把屏幕阅读器的激活和调整转发到控件回调。`RequiresName` 标出除标签和分组外、没有名称的可见控件。

### 画布无障碍节点

在游戏画布中绘制的屏幕可以直接把 gameui 控件提供给屏幕阅读器，无需游戏再次遍历控件树。在 `Layout` 或 `Draw` 之后调用 `BuiltScreen.CanvasNodes`，并用 `d.Node(node)` 把返回的节点加入绘图。节点按从上到下、再从左到右排序，带有标签、按钮、切换、滑块和进度条的角色、边界、名称、值、勾选状态与禁用状态。将画布的 `OnAccessibilityAction` 事件转发给 `BuiltScreen.HandleCanvasAccessibilityAction`，即可让激活和滑块调整使用与指针、键盘相同的控件回调。

屏幕节点可以在 `*.screen.yaml` 中设置 `a11yName`、`a11yDescription` 和 `a11yHidden`。`a11yName` 优先于解析后的 `textKey` 作为朗读名称，`a11yDescription` 提供补充说明，`a11yHidden` 将装饰性内容从遍历中移除。`AccessibleNodeForScreenNode` 使用与画布节点相同的角色映射，并把这些元数据提供给自定义屏幕宿主。

```go
canvas := core.Canvas{
    Draw: func(d *core.Drawing, size core.Size) {
        screen.Draw(d, core.Bounds{Size: size})
        for _, node := range screen.CanvasNodes() {
            d.Node(node)
        }
    },
    OnAccessibilityAction: func(ev core.CanvasActionEvent) {
        screen.HandleCanvasAccessibilityAction(ev)
    },
}
```

## 画布退出确认

画布游戏可以使用 `NewCanvasQuitConfirmation`，无需挂载原生 `QuitConfirmation`。它创建使用同一套 gameui 焦点、指针、触控、键盘和手柄输入动作行为的居中模态 `Root` 与 `SpatialNavigator`，无需启用原生焦点导航。每次打开确认界面时初始焦点都会回到“取消”，`CanSave` 会动态控制是否显示“保存并退出”，`NavBack`、`Back()`、Escape 或 Back 都会取消退出。请在游戏画布中调用 `Draw` 绘制它，并将画布输入事件转发给 `StepActions`、`HandleAction`、`OnKeyDown`、`OnPress`、`OnPointerMove`、`OnPointerDown` 和 `OnPointerUp`。

## 桌面标题栏安全区

隐藏桌面标题栏会通过 `desktop.TitleBar(cx)` 报告窗口控件区域。在构建或布局 screen 时把这些边传给 `ScreenBuildOptions.TitleBar` 或 `BuiltScreen.SetTitleBar`，screen 会让启用了 `safeArea` 的 HUD 和菜单控件避开 macOS、Windows 和 Linux 的标题栏控件区域，同时保持水平居中和 `anchor: fill` 全屏背景不受影响；在全屏或使用 `titleBar: system` 时传入零边会清除标题栏边距并保留平台安全区。`CheckScreen` 会按 macOS（左上控件）和 Windows（右上控件）桌面参考尺寸检查每个界面，若控件与窗口控件重叠则报告 `IssueTitleBarOverlap`。在根视图中挂载 `TitleBarDragRegion(cx)` 即可让窗口控件之间的顶部条带可拖动，且在显示系统标题栏、全屏或非桌面平台上不会拦截游戏输入。

## 关卡选择

`LevelSelect` 基于 `ScrollList` 提供虚拟化滚动关卡网格或地图控件。既可直接填充 `Items`，也可通过 `SetPack` 或 `LevelSelectItems` 从 `progression.Manifest` 与 `progression.Progress` 生成，展示 `LevelLocked`（锁定）、`LevelCurrent`（当前可玩）和 `LevelDone`（已通关）状态卡片、矢量星级与可选的最佳成绩标签。调用 `JumpToCurrent` 会直接滚动到下一个尚未通关的已解锁关卡，点击或激活 `LevelLocked` 项不会触发 `OnSelect`（见[关卡进度](progression.md)）。

## Credits 资源

`CreditsFile` 描述游戏可以与资源一起发布的版本化 `credits.yaml` 文件。`ParseCreditsFile` 会拒绝未知字段、不支持的版本、缺少标题或应用版本以及多余的 YAML 文档。`MarshalCreditsFile` 写入当前版本，输出带编辑器 Schema 注释（`https://nsgo.games/schemas/credits.v1.json`）的 2 空格缩进 YAML，并保持团队成员与条目的书写顺序，因此加载后再保存不会改动文件；显示时可用 `Credits.Sorted` 按名称取得条目。格式说明见[文件格式](formats.md#制作人员名单)页面。

```go
credits, err := gameui.ParseCreditsFile(data)
if err != nil { return err }
view := credits.Credits()
```

## Credits 与 About 界面

`NewCreditsScreen` 根据 `Credits`、团队成员（保持书写顺序）、按许可证分组的资源条目（有 `Source`/`URL` 与 `Notice` 时一并展示）以及 `core.ThirdPartyNotices()` 生成可聚焦、可滚动的致谢界面。NSGo 内置声明中的每个模块标题都会以小标题形式显示（去除原始下划线），较长的声明按页切分（`NoticesPageLines`，默认 100 行）并提供上一页/下一页控件，避免一次性布局全部内容。界面填满布局区域并按宽度自动换行，确保在窄屏手机上也能完整阅读；单页内容超出屏幕时，NavUp 和 NavDown 滚动浏览，滚到底部后再按 NavDown 会把焦点移到返回按钮。没有第三方声明时（如开发构建）显示 `CreditsText.NoNotices` 占位文本。`NewAboutPanel` 显示标题、版本、构建号、平台，以及设置了 `AboutPanelConfig.OS` 时的操作系统版本，并提供用于支持工单的复制按钮（`OnCopy` / `SupportSummary`）、Credits 按钮和返回操作。两个界面在标题、版本或构建号为空时都回退到 `core.App()`，返回按钮和 `NavBack`（手柄 B 键或 Escape）都会调用 `OnBack`。`CreditsOverlay` 以原生 NSGo 弹窗形式把 About 和 Credits 流程挂载在任意游戏的根 `core.View` 上，自动从 `cx.Env()` 读取平台与系统版本、通过 `cx.SetClipboard` 复制支持信息，并在打开时通过 `cx.ReadAsset` 加载随包打包的 `asset:credits.yaml`。`CreditsText` 用于本地化界面文字，未设置的字段沿用 `DefaultCreditsText` 的英文默认值，切换语言时重新构建界面即可。`SettingsMenuConfig.About` 会在设置菜单中增加由 `SettingsText.About` 命名的可选 `SettingsTabAbout` 标签页，`SettingsMenuConfig.OnAbout` 则在设置页脚的 Reset 与 Back 之间加入可选 About 按钮；未配置时设置菜单保持原有五个标签页与页脚不变。

```go
credits := gameui.NewCreditsScreen(gameui.CreditsScreenConfig{
    Credits: creditsFile.Credits(),
    Notices: core.ThirdPartyNotices(),
    OnBack:  closeCredits,
})
about := gameui.NewAboutPanel(gameui.AboutPanelConfig{
    Credits:   creditsFile.Credits(),
    OnCopy:    func(summary string) { cx.SetClipboard(summary) },
    OnCredits: showCredits,
    OnBack:    closeAbout,
})
```

## 3D 世界空间可交互 UI 面板

如需将实时 `*gameui.Root` 直接挂载到 3D 墙面、终端屏幕或弧形驾驶舱 HUD，并获得 3D 深度遮挡、无光照/PBR/自发光着色、脏标记按需重绘以及 3D 射线到 2D 指针/滚轮/触控/键盘交互，可直接将根节点传入 `render3d.NewWorldUIPanel`（别名为 `render3d.UIQuad3D`）。详见 [3D 世界空间可交互 UI 面板](render3d.md#3d-世界空间可交互-ui-面板worlduipanel--uiquad3d)。
