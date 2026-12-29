---
title: input
description: 键盘、鼠标、触控和手柄的具名动作与轴，支持改键和屏幕控件。
group: 核心概念
order: 22
---

`Actions` 可通过 `OnControllerLost` 与 `OnControllerRestored` 报告手柄生命周期变化。回调接收稳定的手柄 ID，并在下一次手柄快照应用时运行。这些回调报告 `Actions` 读到的每只手柄的原始连接变化。

`game/input` 将触摸区域、鼠标按键、指针锁定下的鼠标相对移动、键盘按键与游戏手柄映射为命名动作（action）和轴（axis），在每个 `gameloop.Loop` 固定步长采样一次，并支持通过 `core.Storage` 跨启动持久化。

`GestureRecognizer` 从触摸中识别轻点、双击、长按、四方向滑动、双指捏合与双指平移，并可触发绑定到这些手势的动作（见[触摸手势](#触摸手势)）；`tilemap.Camera.ApplyPinchPan` 可用识别器的双指状态驱动相机。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/input"
```

与 `core.View` 回调和 `gameloop.Loop.Update` 一样，`Actions` 的所有方法都运行在引擎 goroutine 上。

## 定义动作与轴

`Actions` 把逻辑名称（如 `"jump"`、`"left"`、`"right"` 或 `"move_x"`）绑定到一个或多个物理 `Input` 触发器。零值开箱即用，也可以通过 `input.NewActions()` 创建：

```go
actions := input.NewActions()

// 虚拟画布坐标（例如 320×180）下的触摸区域
actions.Bind("left",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 0, Y: 100}, Size: core.Size{Width: 70, Height: 80}}),
	input.Key("left"),     // 按名称，随键盘布局而定
	input.KeyCode("KeyA"), // 按物理位置
)
actions.Bind("right",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 70, Y: 100}, Size: core.Size{Width: 70, Height: 80}}),
	input.Key("right"),
	input.KeyCode("KeyD"),
)
actions.Bind("jump",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 220, Y: 100}, Size: core.Size{Width: 100, Height: 80}}),
	input.MouseButton(core.MouseButtonLeft),
	input.Key("space"),
)
actions.Bind("interact",
	input.MouseRegion(core.Bounds{Origin: core.Point{X: 260, Y: 10}, Size: core.Size{Width: 50, Height: 30}}, core.MouseButtonLeft),
)

// 将一对反向动作组合为 [-1, 1] 的轴
actions.BindAxis("move_x", "left", "right")
```

物理 `Input` 构造函数：

| 构造函数 | 触发条件 |
| --- | --- |
| `TouchRegion(rect)` | 任意按下的触摸手指落在 `rect` 内（按 `core.Bounds.Contains` 判定）。 |
| `MouseButton(btn)` | 鼠标按键 `btn` 在已挂载的视图上处于按下状态。 |
| `MouseRegion(rect, btn)` | 鼠标按键 `btn` 按下且指针位于 `rect` 内。 |
| `Key(name)` | 名为 `name` 的按键处于按住状态，名称与 `core.KeyEvent.Key` 一致（`"a"`、`"space"`、`"left"`、`"shift"`），匹配时不区分大小写。字母随键盘布局而定。 |
| `KeyCode(code)` | 物理位置 `code` 上的按键处于按住状态，名称与 `core.KeyEvent.Code` 一致（`"KeyW"`、`"ArrowLeft"`），在任何布局下都是同一个键。 |
| `GamepadButton(btn)` | `btn` 在 `Actions` 读取的手柄上按下（见下文“游戏手柄”）。 |

调用 `Bind(name, ...)` 会替换 `name` 原有的绑定；不传任何输入或调用 `Unbind(name)` 可解绑。可通过 `Bindings(name)` 与 `AxisBinding(name)` 查询当前绑定，通过 `UnbindAxis(name)` 解绑轴。

## 挂载到视图与坐标映射

使用 `Attach` 将 `Actions` 挂载到游戏的 `core.View` 上。`Attach` 会链式保留视图上已有的事件回调，不会覆盖它们：

```go
view := core.View{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Children: []core.Node{gameCanvas},
}
actions.Attach(&view)
```

也可以手动转发单个事件回调：`OnTouch`、`OnPressDown`、`OnPressUp`、`OnMouseMove`、`OnMouseLeave`、`OnContextMenu`、`OnPointerDelta`、`OnKeyDown` 和 `OnKeyUp`。

- `OnPressDown` 会忽略键盘按压以及有触摸手指处于活动状态时系统合成的指针按压，确保触摸只触发 `TouchRegion`。
- `OnContextMenu` 将右键点击记录为 `ev.Position` 处持续一个步长的 `core.MouseButtonRight` 脉冲。
- `OnMouseLeave` 在指针离开视图时清空按住的鼠标按键。
- 将 `actions.Mixer` 指向游戏的 [`sound.Mixer`](sound.md#web-自动播放与首次交互解锁)，即可在 Web 平台上于首次点击、触摸或按键时自动调用 `Mixer.Unblock()`，重试因浏览器自动播放策略受阻的音乐音轨。

### 将视图坐标映射到虚拟画布

当游戏通过带黑边的 [`screen.Viewport`](screen.md) 绘制时，设置 `MapPoint` 即可让 `TouchRegion` 和 `MouseRegion` 在虚拟游戏坐标下判定：

```go
actions.MapPoint = func(p core.Point) (core.Point, bool) {
	return viewport.ViewToGame(windowSize, p)
}
```

当 `MapPoint` 返回 `false`（例如点在黑边区域）时，该点会被区域判定忽略。

## 接收按键

视图只有在自身拥有键盘焦点时才能收到按键，而点击只会按下视图、不会让它获得焦点，因此游戏通常在整个窗口上接收按键。在运行循环的 scope 中调用一次 `WatchKeys`：

```go
actions.WatchKeys(cx)
actions.WatchLifecycle(cx)
loop.Run(cx)
```

`WatchKeys` 跟随 NSGo 的 `core.KeysDown` 与 `core.KeyCodesDown`，直到 scope 被销毁或调用返回的 `stop`。在文本输入框中键入的按键和输入法组字中的按键永远不算按住。

Escape 是 NSGo 的返回键，也对应平台的返回按钮或手势以及浏览器返回。`WatchKeys` 会把 Escape 报告给绑定了它的动作，但不会消费这个按键，因此一次按下可能同时执行该动作和 `cx.OnBackPress`。暂停和菜单动作不要绑定 Escape，改用 `OnBackPress` 处理返回，这样暂停不会随即又返回上一级。

`WatchLifecycle` 会在 scope 进入 inactive 或 background 时调用 `Reset`，释放键盘、指针、触摸和手柄输入，避免游戏恢复时动作仍保持按下。

`Attach` 同样会挂上 `OnKeyDown` 和 `OnKeyUp`，它们在视图自身拥有键盘焦点时接收按键，例如桌面上设置了 `Focusable` 的游戏视图。`OnKeyDown` 会消费绑定到动作的按键，使快捷键映射（keymap）的绑定以及视图自身的 Return 和 Space 不再处理它；未绑定的按键照常传递。按住按键产生的自动重复不改变任何状态。

无论使用哪种方式：

- 按住的按键在每个步长都保持其动作的 `Pressed`，直到按键抬起；在两个步长之间按下并抬起的按键与轻点一样被锁存一个步长。
- 用 `BindAxis` 把绑定到一对反向按键的两个动作组合为轴：按住负向键时 `Axis` 为 `-1`，按住正向键时为 `+1`，两者都按或都不按时为 `0`。
- 窗口失去键盘焦点时，所有按住的按键都会抬起，并在下一个步长触发 `JustReleased`，玩家切到其他窗口时不会有动作卡住。
- `Reset` 会释放所有按住的按键；此时仍按着的按键会保持释放状态，直到它抬起后再次按下。

挂载的视图在按键按住期间离开视图树时，该按键会一直保持按住，因为 NSGo 不再把它的抬起事件发给这个视图：替换游戏视图时请调用 `Reset`，或改用不依赖视图的 `WatchKeys`。

`Key` 接受 `core.KeyEvent.Key` 报告的名称，不区分大小写。`core.KeyHeld` 额外接受的别名，例如 `"mod"`、`"cmd"` 或 `"option"`，永远不算按住；在 `Env.AppleKeys` 表明 Command 是平台修饰键的平台上绑定 `"meta"`，其他平台绑定 `"ctrl"`。

## 游戏手柄

用 `GamepadButton` 像其他 `Input` 一样绑定手柄按键，用 `BindGamepadAxis` 绑定摇杆轴，再调用一次 `WatchGamepads`，此后每次 `Step` 都会通过 NSGo 的 [`gamepad`](https://github.com/nsgo-dev/nsgo/tree/main/gamepad) 包读取连接到应用的手柄，支持所有具备手柄的目标平台（macOS、iOS、Windows、Linux、Android 和 Web）：

```go
actions.Bind("jump", input.GamepadButton(gamepad.ButtonSouth), input.TouchRegion(jumpRect))
actions.Bind("left", input.GamepadButton(gamepad.ButtonDPadLeft))
actions.Bind("right", input.GamepadButton(gamepad.ButtonDPadRight))
actions.BindAxis("move_x", "left", "right")

// 左摇杆与十字键驱动同一个轴，使用默认的径向死区
actions.BindGamepadAxis("move_x", gamepad.AxisLeftX, input.GamepadAxisOptions{})
// 右摇杆向上推时读数为正
actions.BindGamepadAxis("look_y", gamepad.AxisRightY, input.GamepadAxisOptions{DeadZone: 0.2, Invert: true})

actions.WatchGamepads(cx)
```

按键采用 W3C 标准手柄布局；按键值达到 0.5 即视为按下，因此模拟扳机 `ButtonLT` 与 `ButtonRT` 按到一半时触发。`Axis` 会把摇杆轴与同名的其他绑定（`BindAxis`、`BindMotionAxis`、`VirtualPad` 摇杆）相加，并将结果限制在 `[-1, 1]`。

| `GamepadAxisOptions` 字段 | 作用 |
| --- | --- |
| `DeadZone` | 偏移量低于该值时轴读数为 0，超出部分重新缩放，使读数从 0 平滑升到 1。`0` 使用 `DefaultGamepadDeadZone`（0.15），负值关闭死区。 |
| `Axial` | 仅对该轴单独应用死区。默认对整根摇杆应用径向死区，斜推时方向保持不变。 |
| `Sensitivity` | 在限制范围之前乘以经过死区处理的值（`<= 0` 时为 1）。 |
| `Invert` | 取反。 |

默认情况下一个 `Actions` 读取所有已连接的手柄：任一手柄按下某键即视为按下，摇杆轴取离中心最远的读数。调用 `SelectGamepad(id)`（传入 `gamepad.Pads` 中的 ID）可将单个 `Actions` 限制为只读取某一只手柄，`SelectAnyGamepad` 恢复读取所有手柄；多玩家场景请使用下文的 `Players`。手柄断开时会释放它按住的输入，传给 `WatchGamepads` 的作用域销毁后停止读取。

手柄每个步长轮询一次，因此在两个步长之间完成的按下和松开不会被察觉。测试和回放可以不读取实际手柄，改用 `OnGamepads` 传入 `[]gamepad.Pad` 快照，它会像触摸一样锁存步长之间的按下；`Gamepads()` 返回最近一次读取的状态。

### Steam Deck

`DetectGamepadKind` 和 `DeviceTracker.OnGamepadActivity` 会把名称包含 `Steam Deck`、`SteamDeck` 或 `Valve Handheld` 的手柄报告为 `DeviceGamepadSteamDeck`（`steam_deck`），`IsGamepad` 把它算作手柄。`PromptTable` 依次按 `DeviceGamepadSteamDeck`、`DeviceGamepadXbox`、`DeviceGamepadGeneric`、`DeviceKeyboard` 查找它的提示，因为 Deck 的正面按键沿用 Xbox 布局；用 `Set(action, input.DeviceGamepadSteamDeck, prompt)` 注册 Deck 专用图标。识别只看手柄名称：Steam Input 把 Deck 呈现为虚拟 Xbox 手柄时，报告的是 Xbox。要在这种情况下显示 Deck 提示，请在 `steamworks.Client.RunningOnSteamDeck` 报告运行在 Deck 上时调用 `tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)`：此后追踪器记录的每个手柄（包括经由 `OnGamepad` 和 `OnGamepadActivity` 记录的）都算作 `DeviceGamepadSteamDeck`，当前若是手柄设备也会立即切换。插在 Deck 上的外接手柄同样显示 Deck 提示，除非游戏用 `steamworks.InputBridge.ControllerType().DeviceKind()` 设置覆盖，Steam Input 会逐个手柄报告类型。`SetGamepadOverride(input.DeviceUnknown)` 清除覆盖，`GamepadOverride` 读取当前覆盖。使用 Steam Input 时，玩家绑定的是游戏自己的动作（由 `game steam actions` 根据 `game.yaml` 生成），`steamworks.InputBridge` 在 `Actions` 上按下它们（见 [steamworks](steamworks.md#steam-input)）。

```go
func useDeckPrompts(client *steamworks.Client, tracker *input.DeviceTracker) {
	if client.RunningOnSteamDeck() {
		tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)
	}
}
```

启动显示策略方面，可在 `game.yaml` 中显式设置 `window.fullscreen` 以固定窗口模式，或省略该字段以在桌面端保持窗口化、在 Steam Deck 上通过 `project.File.ApplyWindow(cx, client.RunningOnSteamDeck())`（或配合 `screen.Video` 使用 `WindowSizeFor` 与 `FullscreenFor`）默认以 `1280×800` 全屏启动（见 [project](project.md#steam-deck)）。

### 单人游戏手柄掉线

通过 `actions.SetControllerLossPolicy` 设置 `ControllerLossPolicy{Pause: true}`，即可在最近使用的手柄掉线且这些动作没有其他可用手柄时等待重连。新按下手柄按键，或已绑定的摇杆轴移出死区，都会将该手柄标记为当前设备。键盘按键、鼠标点击或相对移动、触摸开始都会切换输入设备。

在 `Loop.Update` 中继续调用 `actions.Step()`。当 `actions.PausedByControllerLoss()` 为真时跳过游戏模拟，并用同一状态显示重连提示。原手柄重连会恢复游戏。设置 `AcceptOtherController` 后，可按下替代手柄上的新按键恢复。`AcceptKeyboard` 也允许用新按下的键盘按键恢复。如果恢复输入只用于关闭提示，可跳过恢复后的第一步模拟，并在下一步之前重置动作快照。

## 确定性瞄准辅助

`AimAssist` 在每个固定模拟步为鼠标、摇杆和触摸瞄准执行相同的目标选择和修正。传入按稳定顺序排列的 `AimTarget2D` 或 `AimTarget3D`，每个目标包含世界坐标、半径和优先级。`Evaluate2D` 与 `Evaluate3D` 会从 `OuterRadius` 内的可见目标选择最高优先级目标，在 `InnerRadius` 内降低瞄准输入，并按 `Magnetism` 将方向拉向目标。设置 `Snap` 后，误差小于 `SnapAngle` 会直接吸附；`Strength` 在 `[0, 1]` 范围缩放所有效果，设为 0 时方向保持不变。

在固定步更新中执行辅助，并在回放中使用相同的目标顺序。可见性回调由游戏提供，因为只有游戏知道自己的碰撞世界。

## 触觉反馈

`input.NewHaptics(cx)` 会为已分配的手柄通过 NSGo 的 `gamepad.Rumble` 与 `gamepad.StopRumble` 驱动手柄震动，并在未分配手柄时回退到 iOS 与 Android 的 `core.Scope.PlayHaptic` 手机触觉脉冲。设置 `GamepadRumble` 可覆盖默认硬件震动输出，供自定义后端或测试使用。

```go
haptics := input.NewHaptics(cx)
haptics.SetVibrationScale(0.75) // 设为 0 会静音所有反馈；随 Save/Load 持久化
loop.OnPause = haptics.SetPaused

// 本地多人按玩家路由反馈（或直接调用 players.Player(0).Haptics()）：
haptics.For(players.Player(0)).PlayPreset(input.PresetHit)
haptics.For(players.Player(1)).PlayPreset(input.PresetExplosion)

// 在 Loop.Update 中：
haptics.Update(dt)
```

- **手柄与按玩家路由**：独立使用 `Haptics` 时可调用 `SelectGamepad(id)` / `ClearGamepad()` 指定单个手柄；配合 `Players` 使用时可调用 `haptics.For(player)`（以及 `player.Haptics()` / `players.Haptics()` / `players.SetHaptics`）。已分配手柄的玩家只震动其自身手柄；未分配手柄（或因 `DisconnectPolicy.FallbackToKeyboardTouch` 临时回退到键鼠/触控）的玩家则改为触发手机 `PlayHaptic` 脉冲。可通过 `GamepadID()` 查询当前目标手柄。
- **预设与自定义序列**：`PlayPreset` 提供 `PresetHit`、`PresetHeavyHit`、`PresetExplosion` 和可循环触发的短时 `PresetEngine` 片段；`RumblePreset.Steps()` 返回新的 `[]RumbleStep` 切片供检查或组合；`Rumble` 与 `PlayPattern` 运行自定义定时步骤并由 `Update(dt)` 推进。
- **序列文件**：一个 `*.rumble.yaml` 文件保存一个序列，即 `version: 1` 与 `steps`，每步写作 `{low, high, ms}`：马达强度取 0 到 1，为 0 时省略，所以 `{ms: 70}` 是一段停顿；时长为整数毫秒，所有步骤合计不超过 `MaxRumblePatternDuration`（一分钟）。`ParseRumblePattern` 与 `LoadRumblePatternFS` 返回可直接传给 `PlayPattern(steps...)` 的 `[]RumbleStep`，遇到未知字段、未知版本或越界取值时返回标明行号与字段的 `*loaderr.Error`；`EncodeRumblePattern` 用于工具根据音效生成该文件（见[文件格式](formats.md#震动序列)）。
- **强度、无障碍与持久化**：`SetVibrationScale`（范围 0 到 1，默认 1）会按比例缩放 `Rumble`、`PlayPattern` 和 `PlayPreset` 的马达强度，在强度降低时将 `Play` 的碰撞触觉下调档位，并在设为 0 时立即停止并静音所有输出。`SetEnabled(false)` 关闭全部反馈。`Save` 与 `Load` 会将 `Enabled` 与 `VibrationScale()` 以带版本号的 JSON 一并持久化到 `core.Storage`，同时兼容旧版 `"true"`/`"false"` 布尔值。
- **暂停与生命周期**：将 `loop.OnPause = haptics.SetPaused`（或 `loop.OnPause = players.SetPaused`，可同时暂停运动辅助与 `Players.Haptics()`）接上后，打开暂停菜单会立即停止所有玩家正在运行的震动序列，并在 `SetPaused(false)` 前抑制新反馈。应用进入 `core.LifecycleBackground` 或作用域 `cx` 销毁时，震动也会自动停止。

## 屏幕触控控件

在手机上，玩家需要拇指底下的控件。`TouchControls` 按 YAML 文档 `TouchLayout` 绘制一层控件，驱动的命名动作和轴与键盘、手柄相同，所以无论玩家拿的是什么，游戏都读 `Pressed("jump")` 和 `Axis("move")`：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/touchlayout.v1.json
version: 1
reference: {width: 844, height: 390}
maxScale: 1.5
idleAfter: 4s
idleAlpha: 0.45
controls:
  - id: move
    kind: dpad
    anchor: bottomLeft
    offset: {x: 10, "y": 8}
    size: {width: 120, height: 120}
    label: Move
    ways: 8
    left: left
    right: right
  - id: jump
    kind: button
    anchor: bottomRight
    offset: {x: 36, "y": 32}
    size: {width: 110, height: 110}
    label: Jump
    action: jump
    text: JUMP
```

```go
//go:embed controls.touch.yaml
var touchYAML []byte

layout, err := input.ParseTouchLayout(touchYAML)
if err != nil {
	return err
}
touch, err := input.NewTouchControls(cx, layout)
if err != nil {
	return err
}
touch.BindActions(actions)
touch.Haptics = input.NewHaptics(cx)

actions.Attach(&gameView)
touch.Attach(&gameView) // 在 Actions.Attach 之后

// 在 Loop.Update 中，actions.Step() 之后：
touch.Update(dt)

// 在覆盖整个视图的游戏 Canvas 的 Draw 中：
touch.Resize(size, cx.Env().SafeArea())
touch.Draw(d)

// 从没有绘制控件的菜单开始或回到游戏时：
touch.Wake()
```

这一层负责：

- **摆放。** 每个控件贴在安全区的九个锚点之一（`topLeft`、`top`、`topRight`、`left`、`center`、`right`、`bottomLeft`、`bottom`、`bottomRight`），再按 `offset` 向内移动。偏移和尺寸以 `reference` 大小的屏幕上的点为单位，按安全区宽、高与参考尺寸之比中较小的一个缩放，设置了 `maxScale` 时不超过它，因此布局在任何屏幕上都保持比例。控件不会小于 `MinTouchTarget`（44 点），也不会超出安全区。把 `Env.SafeArea`，或在屏幕、模态框占去一部分安全区时把视图作用域的 `core.Insets` 传给 `Resize`；控件使用视图的点坐标，因此不受 `Actions.MapPoint` 影响。
- **显示与隐藏。** `Env.Pointer` 为 `core.PointerCoarse`（手机和平板）时控件一开始就显示，其他设备上先隐藏。在挂载的视图上第一次触摸，或按下某个控件，就显示控件；按键或手柄会再次隐藏它们，来源包括视图的按键事件，以及 `Update` 时 `WatchKeys` 读到的按键和 `WatchGamepads` 读到的手柄。`Tracker` 返回背后的 `DeviceTracker`，`SetVisible` 可直接覆盖；无论哪种方式改变显示状态，下一次按键或手柄操作仍会隐藏控件，下一次触摸仍会显示控件。
- **按钮。** 手指或鼠标在某个控件上时（无论控件是否画出），挂载的视图和它里面的视图都收不到 `OnPress`，不管按下的是这根手指还是别的手指：视图认领了这次触摸，外层的页面或列表才不会跟着滚动。菜单和 HUD 的按钮应叠放在该视图之上，在视图树中与它并列而不是放在它里面；对视图本身的点按从 `OnTouch` 读取。外层没有滚动视图的游戏，也可以在 `Attach` 之后设 `gameView.Responder = nil`，保留它的按压。
- **闲置淡出。** 设置了 `idleAfter` 时，手指离开控件超过这段时间后控件淡到 `idleAlpha`，下次按下时恢复完全不透明。`idleAlpha` 为默认的 0 时控件会完全淡出视野，但仍接收触摸，也仍向读屏软件报告自己。无论游戏是否在绘制控件，闲置时间都在累计，所以控件重新出现时（例如从菜单回到游戏）要调用 `Wake`，否则它们一出现就已经是淡出状态。
- **左手模式。** `mirrored: true`，或运行时调用 `SetMirrored(true)`，把每个控件在屏幕左右两侧互换；方向含义不变。
- **触觉反馈。** 设置了 `Haptics` 时，每次按下都会轻触一下：在按钮上按下、手指滑到另一个按钮上，或方向键摇到新方向。
- **无障碍。** `Draw` 把每个控件命名为画布节点，带上它的 `label`、按钮的按钮角色，以及测试 ID `touch-` 加上它的 `id`，读屏软件和 `nsgotest` 都能找到它们，与透明度无关。`DrawNodes` 只命名、不绘制，供根据 `Controls` 自己绘制控件的游戏使用；`Controls` 列出每个控件的 ID、种类、标签和位置。
- **玩家编辑。** `Layout` 返回布局，`SetLayout` 应用编辑后的布局，`Save` 和 `Load` 以同样的 YAML 存进 `core.Storage`；保存的布局解析失败时，`Load` 保持现有布局不变，并返回指明该键的 `*loaderr.Error`。

### 控件种类

| 种类 | 构建出 | 字段 |
| --- | --- | --- |
| `button` | `VirtualButton` | `action`（必填）、`text` 或 `icon`、`mode`（`hold`、`toggle`、`tap`）、`shape`（`circle`、`rect`） |
| `dpad` | `VirtualDPad` | `up`、`down`、`left`、`right` 动作，`axisX` 和 `axisY` 轴，`ways`（4 或 8），`deadZone` |
| `stick` | 设置了 `UpPositive` 的 `VirtualStick` | `axisX` 和 `axisY` 轴，`deadZone`，`floating`，`radius` |

所有种类都接受 `id`、`kind`、`anchor`、`offset`、`size`、`label` 和 `skin`；上面三种会拒绝它们不接受的字段。按钮模式：

- `hold`：手指按在按钮上时按下动作。
- `toggle`：每次按下切换一次，手指抬起后保持，直到下次按下或 `Reset`。
- `tap`：每次按下只让动作按下一个 `Actions.Step`，与手指停留多久无关。

方向键整体归一根手指所有：拇指不抬起就能在方向间摇动、滑动，滑出圆形后仍继续控制。`ways: 8` 时斜向会同时按下两个方向。`axisY` 向上为 `+1`，与手柄方向键一致。在这一层里，手指从一个按钮滑到另一个按钮上会按下后者，拇指因此可以在相邻按钮间摇动；切换按钮不会以这种方式被按下。

### 皮肤

带 `skin` 的控件绘制精灵图集（例如 `kiln touchkit` 导出的图集）中的区域，取代矢量图形。布局的 `atlas` 给出图集 JSON 相对于布局文件的路径；游戏加载它，再把其中的区域交给 `SetSkinRegions`。图集缺少某个区域时，`SetSkinRegions` 按字段拒绝，此后 `SetLayout` 和 `Load` 也一样。在此之前，控件绘制矢量图形。

```yaml
atlas: touchkit.json
controls:
  - id: move
    kind: stick
    anchor: bottomLeft
    size: {width: 150, height: 150}
    axisX: move_x
    axisY: move_y
    skin:
      idle: stick-base
      knobIdle: stick-knob
      knobPressed: stick-knob-pressed
```

```go
atlas, err := sprite.LoadAtlas(img, touchkitJSON)
if err != nil {
	return err
}
err = touch.SetSkinRegions(func(name string) (input.TouchSkinRegion, bool) {
	f, ok := atlas.Frames[name]
	return input.TouchSkinRegion{Image: atlas.Image, X: f.X, Y: f.Y, W: f.W, H: f.H, OffsetX: f.OffsetX, OffsetY: f.OffsetY, Width: f.Width, Height: f.Height, FlipX: f.FlipX, FlipY: f.FlipY}, ok
})
```

| 种类 | 区域 |
| --- | --- |
| `button` | `idle`，按住或切换为开时用 `pressed`，拉伸铺满它的位置；`text` 或 `icon` 画在上面 |
| `dpad` | `idle`，被手指占有时用 `pressed`，选中某个方向时在上面叠加 `up`、`down`、`left`、`right`；`ways: 8` 时，`upLeft`、`upRight`、`downLeft`、`downRight` 取代该斜向的两个方向 |
| `stick` | 底座用 `idle` 和 `pressed`，摇杆头用 `knobIdle`（必填）和 `knobPressed`，各自铺满当前位置的圆 |
| 插件种类 | `idle`，按下某个动作时用 `pressed`，铺满它的位置；其余区域由工厂按自己的文档读取 |

每个皮肤都需要 `idle`；缺少 `pressed`、`knobPressed` 或某个方向时沿用静止时的图。

### 插件控件种类

包可以在 `init` 函数中用 `RegisterTouchControlKind` 加入自己的种类。它的工厂函数拿到控件的 `TouchControlSpec`，读取用到的通用字段，并从 `options` 读取自己的设置，返回一个 `TouchControl`：也由 `TouchControls` 摆放的 `VirtualControl`。

```go
func init() {
	input.RegisterTouchControlKind("acme.wheel", func(spec input.TouchControlSpec) (input.TouchControl, error) {
		steer := spec.Options["axis"]
		if steer == "" {
			return nil, loaderr.Errorf("options.axis", "name the axis the wheel drives", "a wheel needs options.axis")
		}
		return &wheel{axis: steer, action: spec.Action}, nil
	})
}
```

```yaml
  - id: wheel
    kind: acme.wheel
    anchor: bottomLeft
    size: {width: 160, height: 160}
    label: Steering wheel
    options: {axis: steer, gain: "1.5"}
```

`options` 的值都是字符串。YAML 会读成数字、布尔值或 null 的值要加引号，如上面的 `gain`；`ParseTouchLayout` 会在所在行拒绝没加引号的值，因为它会被读成字符串、保存时又加上引号，从而改动文件。

`VirtualControl` 包含 `Claim`（接管在某点按下的手指）、`Move` 和 `Release`（跟随手指直到抬起）、`Reset`、`ActionNames`、`ActionPressed` 和 `AxisValues`（它驱动的内容），以及 `Draw`；`TouchControl` 再加上 `Place`，接收 `TouchControls` 算出的位置和缩放。`ParseTouchLayout` 接受任何种类，所以布局可以在定义其种类的插件导入之前解析；`NewTouchControls` 拒绝没有注册的种类，并把工厂返回的 `*loaderr.Error` 报告到该控件自己的字段上。`RegisterTouchIcon` 加入按钮的 `icon` 可以引用的图标，内置的有 `arrowUp`、`arrowDown`、`arrowLeft` 和 `arrowRight`；引用未注册图标的按钮改为绘制它的 `text`，没有时绘制 `label`，并由 `Warnings` 报告。两者遇到空名称或重复名称都会 panic。

两个可选接口让插件控件得到内置种类拥有的能力：

- `ButtonControl` 加上 `Button() *VirtualButton`，用于底层是一个 `VirtualButton` 的控件，例如自绘按钮或带冷却的按钮。`VirtualPad` 会直接驱动这个按钮：在它上面按下的手指优先于摇杆和其他控件被接管，可以和相邻按钮之间来回滑动，`ButtonTap` 的按下在一步之后结束；`TouchControls.Button` 返回它，`Draw` 把它命名为按钮。`VirtualPad` 不会为它的手指调用控件的 `Claim`、`Move` 和 `Release`。
- `AccessibleControl` 加上 `Accessibility() (core.Role, bool)`，即 `Draw` 赋给该控件画布节点的角色和选中状态，取代按钮或分组的默认值，例如 `core.RoleSwitch` 以及它是否打开。

### 不用布局的虚拟控件

`TouchControls` 构建的部件也可以单独放在 `VirtualPad` 上使用；`VirtualPad` 把每根手指交给它按下时所在的控件，直到手指抬起：

```go
pad := input.NewVirtualPad()
pad.SlideBetweenButtons = true
pad.AddStick(&input.VirtualStick{AxisXName: "move_x", AxisYName: "move_y", UpPositive: true, Zone: leftHalf, Radius: 56, Floating: true})
pad.AddControl(&input.VirtualDPad{Center: dpadCenter, Radius: 70, Ways: 8, Left: "left", Right: "right"})
pad.AddButton(&input.VirtualButton{Center: jumpCenter, Radius: 48, Label: "JUMP", Action: "jump"})
pad.AddButton(&input.VirtualButton{Center: crouchCenter, Radius: 36, Label: "C", Action: "crouch", Mode: input.ButtonToggle})
pad.BindActions(actions)
```

- `VirtualStick` 的 `AxisY` 按屏幕坐标向下为正，除非设置了 `UpPositive`；设置它，触屏摇杆就能和手柄反转后的摇杆共用一个轴名。
- 普通 `VirtualPad` 默认关闭 `SlideBetweenButtons`，`TouchControls` 中则默认开启。
- 每次按下都会调用 `OnPress`，适合触觉反馈。
- `ButtonTap` 按钮的按下在下一次 `Actions.Step` 结束，因此需要把 pad 绑定到某个 `Actions`。

## 本地多人

`Players` 管理多个玩家槽位（`0` 到 `Len()-1`），每位玩家拥有各自的 `Actions`：每只已连接的手柄最多路由给一位玩家，键盘与指针事件也只转发给已分配对应设备的玩家：

```go
players := input.NewPlayers(2)
for _, p := range players.All() {
	a := p.Actions()
	a.Bind("jump", input.GamepadButton(gamepad.ButtonSouth))
	a.Bind("left", input.GamepadButton(gamepad.ButtonDPadLeft))
	a.Bind("right", input.GamepadButton(gamepad.ButtonDPadRight))
	a.BindAxis("move_x", "left", "right")
	a.BindGamepadAxis("move_x", gamepad.AxisLeftX, input.GamepadAxisOptions{})
}

players.AssignGamepad(0, pad1ID)
players.AssignGamepad(1, pad2ID)
players.WatchGamepads(cx)

// 在 Loop.Update 中：
players.Step()
p0Move := players.Player(0).Axis("move_x")
p1Jump := players.Player(1).JustPressed("jump")
```

- **设备隔离与手柄独占**：`AssignGamepad(index, padID)` 将手柄 `padID` 独占分配给玩家 `index`（若其他玩家原先持有 `padID`，会先解除其分配并释放按住的按键）。在手柄连接前预分配 ID 会记住该槽位，`p.GamepadConnected()` 与 `p.Gamepad()` 用于查询已分配手柄当前是否在线。
- **同键盘分键位与混合设备**：为一位或多位玩家调用 `AssignKeyboard(index)`，并在 `Players` 上调用 `WatchKeys(cx)`（或 `Attach(&view)`）。多位玩家可以共享同一把键盘并使用互不冲突的键位（例如玩家 0 用 WASD + 空格、玩家 1 用方向键 + 回车），也可以让一位玩家用键盘、另一位玩家用手柄——即使两位玩家套用同一套绑定模板，仅分配手柄的玩家也不会响应键盘事件。调用 `AssignPointer(index)` 可将触摸、鼠标和指针锁定事件路由给指定玩家（例如分屏触摸区域或玩家 0 使用键鼠）。
- **自动分配与按键加入大厅**：调用 `AssignUnassignedGamepads()` 可按手柄 ID 升序将未分配的已连接手柄依次分配给尚未分配设备的空槽位（`!p.HasDevice()`）；也可以结合 `UnassignedGamepads()` 与 `NextUnassigned()` 实现“按任意键加入”的大厅流程。使用 `Add()` 动态新增槽位，使用 `UnassignGamepad`、`UnassignKeyboard`、`UnassignPointer` 或 `Unassign` 解除分配。
- **单步轮询、重置与持久化**：`players.Step()` 每步仅轮询一次 `gamepad.Pads` 并步进所有玩家的 `Actions`；`players.Reset()` 重置所有玩家状态并保留槽位、绑定与设备分配；测试和回放可通过 `players.OnGamepads(pads)` 注入手柄快照。每位玩家的按键绑定可通过 `p.Actions().Save` 与 `p.Actions().Load` 各自保存和加载。

### 手柄断开、重连与回退模式

调用 `Players.SetDisconnectPolicy` 可在单人（`NewPlayers(1)`）和本地多人游戏中妥善处理对局途中的手柄断开：

```go
players.SetDisconnectPolicy(input.DisconnectPolicy{
	PauseOnDisconnect:    true,
	AllowReassignOnPress: true,
	OnPause:              loop.SetPaused,
	OnDisconnect: func(ev input.DisconnectEvent) {
		showReconnectPrompt(ev.PlayerIndex)
	},
	OnReconnect: func(ev input.ReconnectEvent) {
		if !ev.ShouldPause {
			hideReconnectPrompt()
		}
	},
})
```

- **立即释放输入并自动暂停**：当某位玩家此前已连接的手柄从快照中消失时，`Players` 会在该步立即释放其按住的按键与摇杆轴、记住丢失的手柄 ID、触发 `OnDisconnect`（`DisconnectEvent`），并在开启 `PauseOnDisconnect`（且未启用回退模式）时调用 `OnPause(true)`。只要 `WatchGamepads` 持有存活的作用域且仍有玩家等待重连，即使 `gameloop.Loop` 已暂停，`Players` 也会在显示帧上自动轮询手柄，以便手柄重连或其他手柄按键时自动恢复循环；若在 `gameloop.Loop` 之外自行驱动轮询，可直接调用 `PollGamepads()`。
- **原手柄重连与按键接管**：原手柄重新连接后会自动恢复该玩家的槽位并触发 `OnReconnect`（`Reassigned: false`）。启用 `AllowReassignOnPress` 时，任意未分配的已连接手柄新按下任一按键即可接管编号最小的断开玩家槽位，并触发 `OnReconnect`（`Reassigned: true`）。待所有需要暂停的断开玩家均已恢复（或手动重新分配/解除分配）后，`Players` 调用 `OnPause(false)` 恢复游戏。
- **单人键盘/触摸回退**：设置 `FallbackToKeyboardTouch: true` 后，手柄断开不会暂停游戏（`DisconnectEvent.FallbackActive == true`、`ShouldPause == false`）。`Players` 会临时为该玩家开启键盘与指针/触摸路由（并保留原有的键盘或指针分配），待原手柄重连或新手柄接管后平滑切回手柄并清理临时回退状态。
- **状态查询**：可通过 `p.GamepadDisconnected()`、`p.FallbackActive()`、`players.DisconnectedPlayers()` 与 `players.PausedByDisconnect()` 驱动提示文案或暂停遮罩。

## 在固定步长中采样

在每次 `gameloop.Loop.Update` 开头调用一次 `actions.Step()`，随后使用 `Pressed`、`JustPressed`、`JustReleased` 和 `Axis` 读取当前步长的输入快照：

```go
loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		actions.Step()

		vx := float32(actions.Axis("move_x")) * 140
		if actions.JustPressed("jump") {
			startJump()
		}
		if actions.JustReleased("jump") {
			cutJumpShort()
		}
		movePlayer(vx, dt)
	},
	Draw: func(alpha float64) {
		frame.Set(alpha)
	},
}
```

- **轻点锁存（Tap latching）**：在两个固定步长之间完成按下并抬起的快速点击会被锁存，确保在下一个步长仍能触发一次 `Pressed` / `JustPressed`，并在再下一步触发 `JustReleased`。
- **`Axis(name)`**：仅负向动作按下时返回 `-1`，仅正向动作按下时返回 `+1`，两者都不按或同时按下时返回 `0`。若 `name` 未绑定为轴，则回退为同名动作按下时返回 `1`、否则返回 `0`。
- **`Reset()`**：清空活动触摸、按住的鼠标键与按键、最近一次手柄状态、待处理的锁存、鼠标相对移动、锁存的运动辅助切换状态与当前步长快照，同时保留所有绑定、辅助配置和指针锁定，因此切换场景后鼠标视角仍然有效。跨越 `Reset` 一直按住的手柄按键在松开之前保持未激活，与按住的鼠标键一致。请在失焦、切后台或切换场景时调用，防止按键卡死。

## 触摸手势

`GestureRecognizer` 把视图的 `core.TouchEvent` 流识别为轻点、双击、长按、四方向滑动、双指捏合与双指平移，并可在与 `Actions` 相同的步长上触发这些手势绑定的动作：

```go
g := input.NewGestureRecognizer(actions)
g.BindGesture("dash", input.GestureSwipeRight)
g.BindGesture("zoom_in", input.GesturePinchOut)
g.BindGesture("zoom_out", input.GesturePinchIn)
g.BindGesture("pan", input.GesturePan)
g.Attach(&view)

loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		g.Update(dt) // 在 Actions.Step 之前，手势绑定的动作才能在当前步按下
		actions.Step()
	},
}
```

在 `Update` 之后读取 `Triggered(kind)`、`Events()` 或绑定的动作。`GestureConfig` 调整阈值，`MapPoint` 在识别前把触点映射到游戏坐标，与 `Actions.MapPoint` 对区域的处理一致。

当某一步恰好有两根手指按下时，`Pan()` 返回两指中点自上一次 `Update` 以来的移动量以及该步是否有效，`PinchCenter()` 返回经过 `MapPoint` 后的中点。`PinchScale()` 是捏合开始以来的总间距比例，`PinchStepScale()` 则是相对上一次 `Update` 的比例，方便相机直接应用该步的缩放。`GesturePan` 会在中点发生移动的每个 `Update` 上触发，移动量在 `GestureEvent.Delta`，中点在 `GestureEvent.Position`；手指静止时 `Pan` 返回有效的零位移，但不会触发 `GesturePan`。

`tilemap.Camera.ApplyPinchPan` 一次应用这两者，并保持手指中点下方的世界坐标点不动：

```go
g.Update(dt)
if cam.ApplyPinchPan(g) && cam.Bounds != nil {
	cam.Clamp()
}
```

起点落在绑定到同一 `Actions` 的 `TouchRegion` 内、或落在绑定到它的 `TouchControls` 控件内的触摸，归该屏幕控件所有，识别器会忽略它直到抬起。因此点按 `fire` 区域只按下 `fire`，不会再触发 `GestureTap`，在摇杆上快速划一下也不会触发滑动。起点在这些控件之外的触摸在其整个生命周期内仍是手势，即使之后经过某个区域。对于 `Actions` 与 `TouchControls` 之外的屏幕控件，设置 `GestureRecognizer.Ignore`。

## 玩家运动辅助

通过 `SetAssists` 在 `Actions`（或本地多人中的每位 `Player`）上启用玩家可选的运动无障碍辅助：

```go
// 声明允许切换或连打辅助的动作（或在 game.yaml 中写 assist:）。
actions.SetActionAssist("sprint", input.ActionAssist{Toggle: true})
actions.SetActionAssist("struggle", input.ActionAssist{Toggle: true, Mash: true, MashRate: 12})
actions.SetActionAssist("pause", input.ActionAssist{}) // 菜单动作永远不会被锁存

actions.SetStepRate(loop.StepRate())
actions.SetAssists(input.Assists{
	Toggle:      []string{"sprint"},
	MashToHold:  []string{"struggle"},
	MinPress:    100 * time.Millisecond,
	AcceptDelay: 500 * time.Millisecond,
})

// 游戏暂停时释放所有已锁存的切换状态。
loop.OnPause = actions.SetPaused
```

| `Assists` 字段 | 行为 |
| --- | --- |
| `Toggle` | 首次有效按下时锁存为按住、下一次有效按下时释放的动作（长按改切换）。 |
| `MashToHold` | 连打类动作：按住时按动作声明的 `MashRate`（未设时为 `DefaultMashRate`，每秒 10 次）持续输出单步按下脉冲；若同时列入 `Toggle`，单按一次即可持续连打直到再次按下或暂停。 |
| `MinPress` | 按键生效前必须连续按住的最短时间（慢速键）；短于 `MinPress` 的误触会被忽略。 |
| `AcceptDelay` | 动作被接受后的冷却时间，期间忽略同一动作的重复按下（防抖键），且不会打断已接受的长按。 |

- **通过 `ActionAssist` 与 `game.yaml` 白名单保护菜单动作**：在 `game.yaml` 中为动作声明 `assist: {toggle: true, mash: true, mashRate: 12}`（由 `project.File.BindInput` 自动注册），或调用 `SetActionAssist`。一旦有任意动作声明了辅助元数据，`Toggle` 与 `MashToHold` 仅对显式允许的动作生效，确保菜单或暂停动作不会被意外锁存。可用 `ToggleableActions()` 与 `MashableActions()` 查询已声明的动作。
- **固定步长求值与回放一致性**：四项辅助全部在 `Step()` 内按固定步长频率（`SetStepRate`，默认 `DefaultStepRate` 即 60 Hz）求值。`MashToHold` 的合成脉冲每次触发之间至少间隔一个释放步长，使 `JustPressed` 每次都触发，且 `replay.Recorder` 与 `replay.Player` 回放完全一致。
- **暂停、重置与持久化**：将 `loop.OnPause = actions.SetPaused`（或 `players.SetPaused`）接上，或调用 `ReleaseToggles()`，即可在暂停时释放所有已锁存的切换；`Reset()` 在失焦或切换场景时清空所有切换状态与计时器。`ToggleActive(name)` 可查询某动作当前是否处于切换锁存状态。`Actions.Save` / `Actions.Load` 会随键位一并持久化 `Assists`，同时也可通过 `save.Settings.InputAssists` 与玩家设置统一保存（参见 [a11y](a11y.md#玩家运动辅助)）。

`ApplyControlSettings(actions, settings)` 将玩家的 `save.ControlSettings` 应用到 `actions` 上绑定的所有手柄摇杆、指针与运动传感器轴，之后新绑定的轴同样生效：每个绑定声明的 `Sensitivity` 乘以对应设备的视角灵敏度（1 表示保持不变），`InvertX` / `InvertY` 分别翻转水平轴与垂直轴声明的 `Invert`，`StickDeadZone` 替换摇杆绑定的死区（0 表示关闭死区）。绑定声明的选项本身保持不变，因此 `Actions.Save` 保存的仍是游戏的取值，再次应用新设置会替换上一次的偏好而不会叠加。`LookScale(settings, input.LookTouch)` 为读取原始位移（如触摸拖动）的相机代码返回经过校验的倍率。`ApplyControlSettingsToHaptics` 调用 `Haptics.SetVibrationScale`，按比例缩放震动与震动序列强度，为 0 时关闭所有触觉反馈，而不会让 `Actions` 持有触觉实例。

### 唤醒空闲的 `OnDemand` 循环

使用带空闲检测的 [`gameloop.Loop`](loop.md#按需绘制与空闲休眠ondemandidlemarkdirty)（设置 `OnDemand: true` 与 `Idle`）驱动菜单密集型、回合制或叙事类游戏时，将 `actions.Wake` 设为 `loop.MarkDirty`，即可在触摸、鼠标按键、键盘按键、已连接手柄状态变化及程序注入触发到来时唤醒循环执行一次 `Step` 并重绘，同时忽略空闲时的鼠标悬停和死区内的摇杆抖动。`TouchControls` 与 `GestureRecognizer` 在绑定了 `Actions` 时会自动通过其唤醒，单独使用时则可设置 `TouchControls.OnWake` 或 `GestureRecognizer.Wake`。

## 通过指针锁定实现鼠标视角

第一人称相机可以把指针轴绑定到鼠标的相对移动，在游戏视图被按下时锁定指针，并用 `Delta` 读取每一步的移动量：

```go
var gameRef core.Ref

actions.BindPointerAxis("yaw", input.PointerX, input.PointerAxisOptions{Sensitivity: 0.003})
actions.BindPointerAxis("pitch", input.PointerY, input.PointerAxisOptions{Sensitivity: 0.003, Invert: true})

view := core.View{
	Ref: &gameRef,
	OnPress: func(core.PressEvent) {
		actions.LockPointer(cx, &gameRef)
	},
}
actions.Attach(&view)

// 在 Loop.Update 中，actions.Step() 之后：
fps.Yaw += actions.Delta("yaw")
fps.Pitch += actions.Delta("pitch")
```

- `PointerX` 读取向右的移动，`PointerY` 读取向下的移动，单位与视图的 `OnPointerDelta` 报告的一致。`Sensitivity` 对其缩放（为零时取 1），`Invert` 取反。
- `Delta(name)` 返回自上一次 `Step` 以来经缩放的移动量，不做截断，因此快速甩动比缓慢移动让相机转得更多。`PointerDelta()` 返回这一步未经缩放的 `(dx, dy)`。`Axis(name)` 把经缩放的移动量与绑定到同名 `name` 的其他轴相加，并把总和截断到 `[-1, 1]`，适合配合较小的 `Sensitivity` 做转向。
- 视图只在持有锁定时才收到移动：`Attach` 会把它的 `OnPointerDelta` 转发给 `actions.OnPointerDelta`。
- 当 `cx.Env().CanLockPointer()` 为 false 或视图已被移除时，`LockPointer(cx, &ref)` 返回 `false` 且不做任何事。请在每次按下时调用它，因为浏览器只在用户手势期间授予锁定；再次锁定会替换之前的锁定。Wayland 下的 Linux 需要支持指针约束与相对移动的合成器。
- `UnlockPointer()` 释放锁定，平台会在原来的位置重新显示指针。释放前收到的移动仍会计入下一步。`Reset()` 不会释放锁定。
- 按下 Escape、窗口失去焦点、隐藏或移除视图同样会释放锁定。`PointerLocked()` 报告平台当前是否持有锁定，且是响应式的，可用来显示恢复提示；`PointerLockRequested()` 只报告 `actions` 是否持有一个尚未被 `UnlockPointer` 释放的请求。下一次按下会重新锁定。

指针轴会与其他绑定一起保存和加载。

## 运动传感器（倾斜与陀螺仪）

使用 `BindMotionAxis` 将加速度计/重力倾斜（`TiltX`、`TiltY`、`TiltZ`）和陀螺仪角速度（`GyroX`、`GyroY`、`GyroZ`）绑定到命名轴，然后调用 `WatchMotion` 订阅 NSGo 的运动传感器流：

```go
actions.BindMotionAxis("steer", input.TiltX, input.MotionAxisOptions{DeadZone: 0.08, MaxRange: 0.6})
actions.BindMotionAxis("pitch", input.TiltY, input.MotionAxisOptions{MaxRange: 0.5})
actions.BindMotionAxis("yaw", input.GyroZ, input.MotionAxisOptions{MaxRange: math.Pi})

motion, err := actions.WatchMotion(cx, input.MotionOptions{
	Orientation: input.MotionOrientationLandscapeLeft,
	Smoothing:   0.25,
	Interval:    16 * time.Millisecond,
})
if err != nil {
	return err
}

// 游戏暂停时停止传感器，恢复时自动重启并保留校准。
loop.OnPause = motion.SetPaused
```

- **屏幕方向映射**：NSGo 在设备的右手自然坐标系下上报运动向量（竖屏时 `+X` 向右、`+Y` 向上、`+Z` 指向屏幕外）。设置 `MotionOptions.Orientation` 可在平滑与校准之前将倾斜和陀螺仪向量旋转到屏幕坐标系：
  - `MotionOrientationPortrait`（零值，默认）：自然竖屏坐标系（`+X`、`+Y`、`+Z`）。
  - `MotionOrientationPortraitUpsideDown`：旋转 180°（`-X`、`-Y`、`+Z`）。
  - `MotionOrientationLandscapeLeft`：逆时针旋转 90°，设备顶部在屏幕左侧（`-Y`、`+X`、`+Z`），与 Android、HarmonyOS 和 Web 上 NSGo 的 `core.OrientationLandscapeLeft` 一致。
  - `MotionOrientationLandscapeRight`：顺时针旋转 90°，设备顶部在屏幕右侧（`+Y`、`-X`、`+Z`）。
  - `MotionOrientationAuto`：根据 `cx.Env().Window()` 的宽高比（或无作用域时通过 `SetWindowSize` 传入的尺寸）推断竖屏或横屏。由于 NSGo 尚未上报当前处于哪一侧横屏，窗口宽大于高时采用 `MotionOptions.LandscapeSide`（默认 `MotionOrientationLandscapeLeft`，也可设为 `MotionOrientationLandscapeRight`）。运行时可通过 `SetOrientation` 切换方向、`Orientation()` 查询当前生效的方向；生效方向变化时会自动重置平滑历史。
- **校准**：调用 `motion.Calibrate()`（或 `actions.CalibrateMotion()`）可在屏幕坐标系中记录玩家当前的中立握持姿态，使 `TiltX`、`TiltY`、`TiltZ` 在该姿态下读数为 `0`。若尚未收到倾斜样本，则会在收到下一条倾斜样本时自动完成校准。`ResetCalibration` 清除中立偏移。
- **暂停与后台**：应用进入 `core.LifecycleBackground` 时 NSGo 会自动暂停 `WatchMotion`，作用域销毁时自动停止。将 `loop.OnPause = motion.SetPaused` 接上后，打开暂停菜单时同样会停止传感器流（清空实时和快照读数，同时保留校准与选项），恢复游玩时自动重新订阅。调用 `Stop()` 会永久停止监听，直到再次调用 `Start(cx)`。
- **叠加与测试**：运动轴会与同名的 `BindAxis`、`BindGamepadAxis`、`BindPointerAxis` 及 `VirtualPad` 摇杆叠加（限制在 `[-1, 1]` 内），并随 `Save` / `Load` 持久化。在无实时传感器的单元测试或回放中，可用 `NewMotionInput`（或调用 `actions.OnMotion`）直接注入 `core.MotionSample`。

## 保存与加载绑定

使用 `Save` 和 `Load` 将自定义按键绑定（包括手柄按键与摇杆轴）以 JSON 形式持久化到 `core.Storage`：

```go
// 保存当前所有动作和轴绑定
if err := actions.Save(cx.Storage(), "controls.v1"); err != nil {
	// 可处理 *core.StorageFullError
	log.Println("save controls:", err)
}

// 启动时先绑定默认键位，再合并玩家保存的绑定
found, err := actions.Load(cx.Storage(), "controls.v1")
if err != nil {
	log.Println("corrupt saved controls, keeping defaults:", err)
}
_ = found
```

`Load` 按名称合并动作（包括触发器与修饰器）、映射上下文、反向动作轴、运动轴、指针轴、手柄摇杆轴与二维向量：存档中出现的名称会替换当前对应绑定，未出现的名称则保留当前（默认）绑定。对于已经推入 `Actions` 的上下文，`Load` 会合并其已保存的动作绑定，同时保留运行时的优先级与启用状态。这样新版本新增的键位在加载旧版本存档时仍保持默认绑定。

通过 `Unbind`、`UnbindInContext`、`UnbindAxis`、`UnbindMotionAxis`、`UnbindPointerAxis`、`UnbindGamepadAxis` 或 `UnbindVector`（或不带输入调用 `Bind`）显式解绑的条目也会由 `Save` 记录下来（动作写为 `[{"kind":"none"}]`，反向动作轴与向量写为 `{}`，运动轴、指针轴与手柄轴写为 `{"axis":"none"}`），因此 `Load` 会保持它们未绑定，而不会恢复默认键位。如果需要按存档快照完整替换所有绑定与上下文、丢弃存档中未出现的默认绑定，请改用 `LoadReplace`。

当 `key` 不存在时，`Load` 和 `LoadReplace` 都返回 `(false, nil)` 并保留现有默认绑定；若存储内容不是有效 JSON、包含未知字段或格式版本未知，则返回 `(false, err)` 且不改动当前绑定。

## 映射上下文

映射上下文是一种玩法模式（如步行、驾驶或菜单）下的一组具名绑定。模式开始时用 `PushContext` 推入，结束时用 `PopContext` 移除，而不必在每次切换时对每个动作调用 `Bind` 与 `Unbind`：

```go
actions.Bind("interact", input.Key("enter"))

actions.PushContext(input.InputContext{
	Name:     "menu",
	Priority: 10,
	Bindings: map[string][]input.Input{
		"confirm": {input.Key("enter"), input.GamepadButton(gamepad.ButtonSouth)},
		"back":    {input.Key("escape")},
	},
})
// 菜单推入期间，Enter 触发 "confirm"，不再触发 "interact"。
actions.PopContext("menu")
```

已启用上下文的绑定与 `Bind` / `BindAction` 建立的绑定一起参与求值。上下文中绑定的物理输入会被消费：优先级更低的上下文以及 `Bind` 建立的绑定都看不到它，因此绑定同一按键的两种模式不会同时触发。`Priority` 越高越优先，优先级相同时后推入的上下文优先。以已推入的名称再次推入会替换原上下文。`SetContextEnabled(name, false)` 关闭某个上下文但保留其位置，`Contexts()` 按优先顺序（最高在前）列出已启用的上下文，`AllContexts()` 列出所有已推入的上下文（包含已禁用的）。输入按整体比较，因此两个触摸区域只有在边界完全相同时才会互相消费。

使用 `BindInContext`、`BindActionInContext` 和 `UnbindInContext` 可在已推入的上下文内改键或解绑，使用 `ContextBindings` 与 `ContextActionBindings` 可检查上下文绑定。`ActionNames` 包含上下文中绑定的动作，而 `Bindings` 仅覆盖顶层 `Bind` 建立的绑定；`Save` 与 `Load` 会按上下文持久化绑定。`Reset` 会保留已推入的上下文。每个 `Player` 都在自身 `Actions` 上提供了 `PushContext`、`PopContext`、`SetContextEnabled`、`Contexts`、`Vector` 与 `Phase` 便捷方法。

## 向量动作

`BindVector` 从两条轴读取一个二维动作，`BindVectorSpec` 则支持从两条轴（`X`、`Y`）、四个方向动作（`Left`、`Right`、`Up`、`Down`）和/或手柄摇杆（`GamepadStickLeft`、`GamepadStickRight`）组合读取二维动作，并可附加 `Modifiers`。`Vector` 以 `math2d.Vec2` 返回当前步的值：

```go
actions.BindVectorSpec("move", input.VectorSpec{
	Left:  "left",
	Right: "right",
	Up:    "up",
	Down:  "down",
	Stick: input.GamepadStickLeft,
})

v := actions.Vector("move")
```

长度大于 1 的向量（例如同时按住两个数字轴）会缩放回长度 1，使斜向移动不会比直线更快；较短的向量（例如摇杆只推了一部分）按原值返回。设置 `Raw: true` 可跳过长度规范化。`SetVectorModifiers` 为向量附加有序 `Modifier` 变换（`ModifierNegate`、`ModifierSwizzle`、`ModifierScale`），`UnbindVector`（或以空轴调用 `BindVector`）解除绑定，`VectorBinding`、`VectorSpec` 与 `VectorNames` 用于查询已绑定的向量。`SetVector(name, x, y)` 从下一次 `Step` 起为已绑定的向量加上注入值，直到 `ClearVector` 或 `Reset`，与 `SetAxis` 对轴的作用相同。

## 固定步长触发器、阶段与修饰器

通过 `BindAction`、`BindActionInContext`、`InputContext.ActionBindings` 或 `game.yaml`（任意绑定上的 `trigger` 与 `modifiers`）为物理输入附加固定步长 `TriggerSpec` 与 `Modifier` 列表：

```go
actions.SetStepRate(60)
actions.BindAction("charge", input.ActionBinding{
	Input:   input.Key("e"),
	Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 500},
})
actions.BindAction("heavyAttack", input.ActionBinding{
	Input:   input.MouseButton(core.MouseButtonLeft),
	Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "shift"},
})
```

五种触发器全部严格在固定步长 `Actions.Step()` 中按 `StepRate()` 求值，确保实时游玩与 [`replay`](replay.md) 回放逐位一致：

| `TriggerKind` | 行为 |
| --- | --- |
| `TriggerHold`（`hold`） | 持续按住达到 `TimeMillis`（默认 `DefaultHoldTimeMillis`，500 ms）后触发；提前松开报告 `PhaseCanceled`。 |
| `TriggerTap`（`tap`） | 在 `TimeMillis`（默认 `DefaultTapTimeMillis`，200 ms）内松开时触发；按住超过阈值报告 `PhaseCanceled`。 |
| `TriggerDoubleTap`（`doubleTap`） | 在首次轻击后的 `IntervalMillis`（默认 `DefaultDoubleTapIntervalMillis`，300 ms）窗口内完成第二次轻击时触发。 |
| `TriggerChord`（`chord`） | 在按住本绑定的同时 `With` 指定的动作也处于按下状态时触发；自引用与循环依赖会安全拒绝触发。 |
| `TriggerRepeat`（`repeat`） | 按下时立即触发，之后在按住期间每隔 `IntervalMillis` 触发一次（可选 `TimeMillis` 初始延迟），并在脉冲之间保持释放步长，使 `JustPressed` 与回放捕获每一次重复触发。 |

每步调用 `Actions.Phase(name)`（或 `Player.Phase(name)`）查询生命周期阶段：`PhaseNone`、`PhaseStarted`、`PhaseOngoing`、`PhaseTriggered`、`PhaseCompleted` 或 `PhaseCanceled`。无触发器的普通动作在按下时返回 `PhaseTriggered`，在 `JustReleased` 时返回 `PhaseCompleted`。

绑定级 `Modifiers`（`ModifierNegate`、`ModifierSwizzle`、`ModifierScale`）按顺序通过 `ApplyModifiers` 变换求值结果，可用于缩放或反转 `Axis` 标量贡献，或在 `Vector` 中组装二维向量。非有限值或负数缩放因子会被 `Modifier.Validate` 拒绝，并在运行时安全忽略。

## 字形集与提示

`GlyphSet` 是版本 1 的 YAML 文件，把设备族（`keyboard`、`mouse`、`touch`、`xbox`、`playstation`、`nintendo`、`steam_deck`、`gamepad`）和输入标记映射到提示。标记就是 `game.yaml` 中写出的绑定名：`Key` 绑定的键名（`space`、`e`），`KeyCode` 绑定的键位码（`Space`、`KeyK`），或 `Actions.Save` 写出的鼠标、手柄按键名（`left`、`south`、`left_shoulder`、`dpad_up`），因此 `game.yaml` 中的 `leftShoulder`、`dpadUp` 对应 `left_shoulder`、`dpad_up`。触摸区域绑定使用输入标记 `tap`。`input.ParseGlyphSet` 会拒绝未知字段、尾随文档、缺失或不支持的版本以及空设备或空条目，并返回带字段与源行的 `*loaderr.Error`；`input.EncodeGlyphSet` 会先校验，再按排序键写出确定性的 YAML。

用 `PromptTable.SetGlyphSet` 安装字形集后调用 `PromptForBindings(action, actions, tracker)`。它先返回为当前设备明确注册的表项，再沿设备回退链在字形集中查找动作当前绑定（包括启用的映射上下文）里第一个该设备能按下的绑定，最后才使用表的回退链和动作名。`DefaultPromptTable` 为常用动作提供回退提示。`PromptFor(action, tracker)` 只读取表。在 `Attach` 之外调用 `DeviceTracker.WatchKeys(cx)`，可在没有任何视图持有焦点时检测整个窗口的键盘使用；在文本输入框中键入或由输入法组字的按键会被忽略，调用返回的 `stop` 即可解除监听。

[占位资源包](placeholder.md)通过 `placeholder.PromptGlyphs()` 提供 CC0 字形集及其图集。手柄上没有专用字形的按钮使用通用手柄字形。

## 指针与触摸快照

`Actions.Pointer` 通过区域绑定使用的同一个 `MapPoint` 变换返回最新指针位置。`Actions.Touches` 按稳定顺序返回当前触摸 ID，游戏逻辑可以从一个输入所有者读取它们，不必重复视图回调。滚轮累计和回放字段仍是独立扩展。

## 在 game.yaml 中配置上下文、向量与触发器

可在 [`game.yaml`](project.md#文件内容) 中直接声明 `input.contexts`、`input.vectors` 以及绑定级 `trigger` 和 `modifiers`，并通过 `project.File.BindInput` 一次性应用。编辑器的输入映射页面会展示并编辑已声明的上下文，并支持完整的撤销/重做。

## 手柄重连面板

使用[游戏界面的重连面板](gameui.md#手柄重连面板)提示玩家游戏因手柄断开而暂停。游戏在暂停期间继续采样输入，恢复策略接受手柄或按键时隐藏面板。可从 `PromptTable` 提供重连字形，并从字符串目录提供与恢复策略一致的提示文字。
