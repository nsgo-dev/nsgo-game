---
title: Loop
description: 以固定频率更新、按显示器频率绘制，支持暂停、慢动作和无头运行。
group: 核心概念
order: 18
---

`gameloop.Loop` 在 NSGo 作用域的显示帧上驱动固定步长更新与插值绘制，并在应用进入后台时自动暂停。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/gameloop"
```

## 固定步长如何工作

不同显示器的刷新率各不相同（60 Hz、90 Hz、120 Hz 或可变刷新率）。如果直接拿每帧原始时间差推进物理逻辑，跳跃高度和碰撞结果会随刷新率变化。

`Loop` 把逻辑模拟和画面绘制解耦：

```go
type Loop struct {
	Rate               int                    // 每秒更新次数，0 表示 60
	MaxSteps           int                    // 单帧最多运行的更新次数，0 表示 max(1, Rate/10)
	Paused             bool                   // 停止 Update 随显示时间推进
	PauseOnLeave       LeaveMode              // LeaveNone、LeaveBackground 或 LeaveInactive
	PausedAwake        time.Duration          // 暂停或 OnDemand 空闲后保持屏幕常亮的宽限期
	AllowDisplaySleep  bool                   // 从不保持屏幕常亮，用于无需一直观看的场景
	TimeScale          float64                // 模拟时间倍率，<= 0 或非有限数时取 1
	DrawRate           int                    // 限制每秒最多调用 Draw 的次数，<= 0 表示不限制
	MatchDisplayToRate bool                   // DrawRate 未设置时请求显示器使用 Rate
	OnDemand           bool                   // 未运行 Update 的帧跳过 Draw，除非调用了 MarkDirty
	Idle               func() bool            // 配合 OnDemand 使用，返回 true 时同时跳过 Update 和 Draw
	Immersive          bool                   // 未暂停时隐藏手机系统栏
	Update             func(dt time.Duration) // 按固定步长 dt（始终为 1/Rate 秒）推进游戏状态
	PausedUpdate       func(dt time.Duration) // 暂停期间按 Rate 与显示时间运行，忽略 TimeScale
	RealUpdate         func(dt time.Duration) // 无论是否暂停或缩放，始终按 Rate 与显示时间运行
	Draw               func(alpha float64)    // 绘制这一帧，alpha 在 [0, 1) 之间
	FrameTime          func(dt time.Duration) // 在本帧更新前接收帧长
	OnPause            func(paused bool)      // Paused 状态变化时回调
	OnLeave            func(background bool)  // 失去焦点、进入后台或退出时触发一次
}

func (l *Loop) Run(cx *core.Scope) (stop func())
func (l *Loop) SetPaused(paused bool)
func (l *Loop) HoldPause() (release func())
func (l *Loop) SetTimeScale(scale float64)
func (l *Loop) Step(n int)
func (l *Loop) StepOnce()
func (l *Loop) StepNow(n int) int
func (l *Loop) Stop()
func (l *Loop) MarkDirty()
func (l *Loop) HandleLeave(background bool)
```

在 NSGo 的 `RequestAnimationFrame` 触发每个显示帧时：

1. 循环把距上一帧经过的时间累加到累加器中。
2. 只要累加器里还包含至少一个完整步长（`time.Second / time.Duration(Rate)`），就减去一个步长并调用一次 `Update(step)`。单个显示帧可能运行零次、一次或多次更新。
3. 当剩余时间不足一个完整步长时，以 `alpha = float64(acc) / float64(step)`（范围 `[0, 1)`）调用一次 `Draw(alpha)`。

`Run` 每一帧都会读取 `Rate`、`MaxSteps`、`Update` 和 `Draw`，所以你可以在循环运行期间随时替换回调或调整频率。

## 用 alpha 做插值

当显示刷新率不能被 `Rate` 整除时（例如在 120 Hz 显示器上跑 60 Hz 模拟），直接绘制 `Update` 的最新状态会产生肉眼可见的抖动，因为有的显示帧跑 0 次更新，有的跑 1 次。

做法是在 `Update` 中保存上一步和当前步的位置，在 `Draw` 中把 `alpha` 写入 `core.Signal[float64]`，并在 `core.Canvas.Draw` 中插值：

```go
func Ball(cx *core.Scope) core.Node {
	var x, last float32
	alpha := core.NewSignal(cx, 0.0)

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			last = x
			x += 120 * float32(dt.Seconds())
		},
		Draw: func(a float64) {
			alpha.Set(a)
		},
	}
	loop.Run(cx)

	return core.Canvas{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Draw: func(d *core.Drawing, _ core.Size) {
			at := last + (x-last)*float32(alpha.Get())
			d.SetFillColor(core.RGB(0xff5a1f)).FillRect(at, 40, 16, 16)
		},
	}
}
```

由于只有 `Canvas.Draw` 读取了 `alpha`，每次更新它只会触发画布重绘，不会重新计算或提交外层视图树。

## 卡顿保护与 MaxSteps

如果某一帧耗时远超平常（例如调试器断点、单帧过重或设备卡顿），试图一次性补跑所有落下的步长会让下一帧更慢，陷入“死亡螺旋”。

`MaxSteps` 限制单个显示帧最多执行多少次 `Update`：

- 当 `MaxSteps <= 0` 时，默认值为 `max(1, Rate/10)`，即 0.1 秒内的步数（60 Hz 下为 6 步，120 Hz 下为 12 步）。
- 当单帧达到 `MaxSteps` 上限时，循环会丢弃超出的完整步长（`acc %= step`）并直接进入 `Draw`。此时游戏会短暂变慢，而不是彻底卡死。

如果物理计算较重，可以显式设一个更小的上限（例如 `MaxSteps: 3`）：

```go
loop := &gameloop.Loop{
	Rate:     60,
	MaxSteps: 3,
	Update:   stepWorld,
	Draw:     renderWorld,
}
```

## 帧时间

每帧累加的是它的时间戳与上一帧时间戳之差，原样采用 `RequestAnimationFrame` 给出的值。平台为显示帧打时间戳时，这就是显示器自己的帧时间，所以一帧的长度是显示器的帧长，而不取决于引擎何时处理到这一帧；其他平台上则是图时钟的时间。循环开始或恢复后的第一帧累加从那一刻到它时间戳的时间；显示器以帧将显示的时刻打时间戳时，这个时间戳可能领先一帧，因此循环的时间就是显示出来那一帧的时间。时间戳早于循环开始或恢复时刻的帧不累加任何时间，因此恢复运行永远不会让累加器倒退，下一帧则从那一刻起累加。

设置 `FrameTime` 可以在本帧的更新之前读取每帧的帧长，即它累加的时间，不累加时间的帧传入 0；[quality](quality.md) 的 `Selector` 这类帧时间统计就读取它。从后台回来的第一帧从窗口重新显示时开始计时，不包含离开的时间；`FrameTime` 中也可以调用 `Run` 返回的 `stop`，这会在任何更新之前结束本帧。设置了 `Paused` 时它同样会被调用，只想统计实际模拟的帧的调用方需要自己跳过这些帧。

```go
loop := &gameloop.Loop{
	FrameTime: func(dt time.Duration) { selector.Observe(dt) },
	Update:    stepWorld,
	Draw:      renderWorld,
}
```

## 暂停与同步子系统

`SetPaused(true)`（或直接将 `Paused` 设为 `true`）会停止 `Update` 推进而保持 `Draw` 继续运行，取消暂停后不会产生补帧积压。设置 `OnPause` 可以让 [`sound.Mixer`](sound.md#随游戏暂停) 等子系统与循环的暂停状态保持同步：

```go
mixer.SetPauseExempt("ui", true)
loop := &gameloop.Loop{
	Rate:    60,
	OnPause: mixer.SetPaused,
	Update:  stepWorld,
	Draw:    renderWorld,
}
loop.Run(cx)
```

- 暂停状态变化时，`SetPaused` 会立即调用 `OnPause`（重复设置相同值不会再次触发）。
- `HoldPause` 获取一个带引用计数的暂停保持并返回幂等释放函数。暂停保持与 `SetPaused` 相互组合：只要仍有保持生效或游戏自身处于暂停状态，循环就保持暂停，直到两者全部解除才恢复。
- 直接修改 `Paused` 字段会在下一帧触发 `OnPause`（若在 `Update` 中修改，则在同一帧触发）。
- 如果调用 `Run` 时 `Paused` 已经为 `true`，`Run` 会先调用一次 `OnPause(true)`。
- 在默认的 `PauseOnLeave: LeaveNone` 下，应用切入后台不会触发 `OnPause`；`Loop.Run` 和 `sound.NewMixer` 都直接监听 `core.Env.Lifecycle`，因此在切入后台和切回前台时两者同步暂停和恢复，且不会清除仍然打开的暂停菜单状态。设置为 `LeaveBackground` 或 `LeaveInactive` 时，匹配的离开事件会调用 `SetPaused(true)`，从而触发一次 `OnPause(true)`。

## 暂停时或忽略时间缩放的更新（`PausedUpdate`、`RealUpdate`）

顿帧冻结与慢动作往往需要场景中的一部分逻辑继续按真实显示时间步进——例如叠加在冻结场景上的暂停提示动画、顿帧期间继续衰减的相机震动，或子弹时间下按真实秒数跳动的 HUD 计时器：

- **`PausedUpdate`**：在 `Paused` 为 `true` 时按 `Rate` 和未缩放的显示时间运行，忽略 `TimeScale`（同样受 `MaxSteps` 限制）。配合 `entities.Scheduler.StepPaused` 使用，即可在玩法冻结期间运行 `ProcessWhenPaused` 与 `ProcessAlways` 系统。
- **`RealUpdate`**：无论循环是否暂停或设置了 `TimeScale`，始终按 `Rate` 和未缩放的显示时间运行（同样受 `MaxSteps` 限制）。配合 `flow.Timers.UpdateReal` 使用，可让 `flow.ClockReal` 计时器（如顿帧恢复或界面冷却）按真实显示秒数计时。
- **执行顺序与确定性**：每一帧的显示时间更新都在 `Update` 之前执行，因此在 `RealUpdate` 中触发暂停会立刻阻止当前帧的 `Update`，而在 `Update` 中排入的 `ClockReal` 顿帧计时器也能从下一帧起获得完整时长。`Loop.Steps()` 和 `Loop.Elapsed()` 只统计 `Update` 步数（未暂停缩放步或显式 `Step`/`StepNow`），不会影响确定性与回放。
- **示例**：参见 [`examples/hitstop`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/hitstop)，展示顿帧、相机震动、慢动作与覆盖在实时场景上的暂停界面的完整组合。

```go
loop := &gameloop.Loop{
	Rate:    60,
	OnPause: timers.SetPaused,
	Update: func(dt time.Duration) {
		_ = sched.Step(world, dt)
		timers.Update(dt)
	},
	PausedUpdate: func(dt time.Duration) {
		_ = sched.StepPaused(world, dt)
	},
	RealUpdate: func(dt time.Duration) {
		timers.UpdateReal(dt)
	},
	Draw: renderWorld,
}
```

## 缩放模拟时间（`TimeScale`）

`TimeScale`（或 `SetTimeScale`）用于慢动作或快进，同时保持传给 `Update` 的固定步长 `dt` 不变：

- `0.5` 使每秒执行的 `Update` 次数减半；`2.0` 使每秒执行的次数翻倍（仍受单帧 `MaxSteps` 限制）。
- 小于等于 `0` 的值（以及 `NaN` 和 `±Inf`）默认按 `1` 处理。

```go
loop.SetTimeScale(0.25) // 子弹时间慢动作；Update 仍接收固定 dt == 1/Rate
```

## 暂停时单步推进（`Step`、`StepOnce`、`StepNow`）

在 `Paused` 为 `true` 时，可以在不取消暂停的情况下按精确的固定步数推进模拟：

- `Step(n)` 排入 `n` 次固定步长 `Update`，在下一显示帧执行并随后调用 `Draw(0)`（非正数不做任何事）。
- `StepOnce()` 等价于 `Step(1)`。
- `StepNow(n)` 立即同步执行 `n` 次固定步长 `Update` 和一次 `Draw`（无论 `Paused` 是 `true` 还是 `false`），并返回实际执行的步数，适合确定性测试与编辑器回放工具。

在开发构建中，[`gamedebug`](gamedebug.md#暂停单步与缩放循环) 的浮层与控制台驱动同一组方法：`F8`（浏览器中也可用 `Pause`/`Break`）调用 `SetPaused`，F10 在暂停时调用 `StepOnce`，`-` 与 `=`/`Shift+=` 在 1/8 到 4 之间将 `TimeScale` 减半或翻倍，控制台还提供 `pause`、`step [n]` 与 `timescale <x>` 命令。

## 限制绘制帧率（`DrawRate`）

设置 `DrawRate` 可以限制每秒最多调用 `Draw` 的次数，同时保持 `Update` 按 `Rate` 运行（例如低电量模式下保持 60 Hz 物理更新但以 30 fps 渲染）。小于等于 `0` 时不限制绘制频率，跟随显示器刷新率。

同时启用 `OnDemand` 与 `DrawRate` 时，若 `MarkDirty` 在下一次绘制间隔到来前触发，脏标记会保留并在间隔到达后执行绘制。

## 让显示器匹配更新频率（`MatchDisplayToRate`）

`Loop` 会在条件允许时请求主机降低显示刷新率。设置正数 `DrawRate` 后，该值会成为首选显示频率，因此低电量模式下的帧率上限也会减少面板满频运行带来的唤醒。`DrawRate` 未设置时，可将 `MatchDisplayToRate` 设为 `true`，让显示器跟随固定更新频率。暂停循环和空闲的 `OnDemand` 循环会请求保守的 60 Hz 空闲频率，在 60 Hz 显示器上保持通常节奏，在高刷新率面板上减少唤醒。主机可能选择其他受支持的频率。

## 按需绘制与空闲休眠（`OnDemand`、`Idle`、`MarkDirty`）

菜单密集型、回合制和叙事类游戏经常需要静止等待玩家点击或按键。同时设置 `OnDemand: true` 与 `Idle`，即可在没有动画进行时完全跳过更新和绘制：

- **不设置 `Idle`**：`OnDemand: true` 会在未执行 `Update` 的帧上跳过 `Draw`，除非调用过 `MarkDirty()`（例如 30 Hz 模拟在 60 Hz 显示器上每秒绘制 30 次，`Paused: true` 的循环仅在 `Step` 或 `MarkDirty` 时绘制）。
- **设置 `Idle`**：当 `OnDemand` 为 `true`、`Paused` 为 `false` 且 `Idle()` 返回 `true` 时，循环在显示帧上同时跳过 `Update` 和 `Draw`，且不累加经过的时间（因此之后唤醒时不会出现补帧积压）。
- **输入唤醒（`MarkDirty`）**：调用 `MarkDirty()` 请求在下一帧执行 `Draw`；当未暂停的 `OnDemand` 循环处于空闲状态时，`MarkDirty()` 还会为下一帧排入一次固定步长 `Update`，以便采样输入并推进状态。两帧之间多次调用 `MarkDirty()` 会合并为单次唤醒步。如果该次 `Update` 启动了持续工作（使 `Idle()` 返回 `false`），固定步长循环会恢复连续运行，直到 `Idle()` 再次返回 `true`。
- **接入输入**：将 [`input.Actions`](input.md#唤醒空闲的-ondemand-循环) 的 `actions.Wake` 设为 `loop.MarkDirty`（未绑定 `Actions` 时则设置 `TouchControls.OnWake` 或 `GestureRecognizer.Wake`），并在 `Update` 之外修改状态的视图回调（如按钮 `OnPress`）中调用 `loop.MarkDirty()`。

```go
loop := &gameloop.Loop{
	Rate:     60,
	OnDemand: true,
	Idle: func() bool {
		return fadeLeft == 0 && typewriter.Done() && !autoMode
	},
	Update: func(dt time.Duration) {
		actions.Step()
		handleInput()
		stepAnimations(dt)
	},
	Draw: func(float64) {
		frame.Update(func(v uint64) uint64 { return v + 1 })
	},
}
actions.Wake = loop.MarkDirty
loop.Run(cx)
```

## 后台暂停与停止

`Loop.Run` 会监听 `cx.Env().Lifecycle()`：

- **`core.LifecycleBackground`**（桌面端窗口最小化、隐藏或被完全遮挡；iOS/Android 应用退到后台）：循环取消挂起的帧请求，不再运行任何更新。
- **`core.LifecycleActive` 或 `core.LifecycleInactive`**（窗口可见，包括桌面端失焦但可见）：循环照常运行。从后台切回前台时，它会把时钟锚点重置为 `cx.Now()`，离开期间不会触发任何补帧更新。
- 将 `PauseOnLeave` 设为 `LeaveInactive` 可在失去焦点时暂停一次，设为 `LeaveBackground` 则只在进入后台时暂停。暂停状态会一直保留，直到调用 `SetPaused(false)`。每次离开 active 生命周期时，`OnLeave` 会调用一次，并接收一个表示是否进入后台的参数，适合在这里保存进度。它读取的信号不会让循环订阅，因此这些信号之后变化也不会再次调用它。
- 如果仍在运行的循环尚未处理当前这次进入后台的事件，作用域退出时也会调用 `OnLeave`。调用 `Run` 返回的停止函数后，该次运行的生命周期与退出回调也会停止。
- `shmup2d` 模板会在失去焦点或进入后台时暂停正在进行的游戏。暂停菜单会保持打开，直到玩家选择**继续**。

以下任一情况发生时，循环会永久结束：

- 作用域 `cx` 被销毁（例如切换页面，或用 `core.Show` 隐藏组件）；
- 调用 `Run` 返回的 `stop` 函数。

重复调用 `stop()` 是安全的，在 `Update` 内部调用同样安全：如果 `Update` 停止了循环，当前帧后续的更新和 `Draw` 都不会再执行，应用前后台切换也不会重启它。

```go
var stop func()
loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		if gameOver {
			stop()
		}
	},
	Draw: func(alpha float64) {
		frame.Set(alpha)
	},
}
stop = loop.Run(cx)
```

## 保持屏幕常亮

当循环在前台运行且处于活动状态（未处于 `Paused`，且未处于 `OnDemand` + `Idle` 空闲状态）时，`Loop.Run` 会持有显示常亮锁（`core.Scope.KeepAwake`，`Display: true`），防止游玩中途屏幕变暗或自动锁屏：

- **进入后台、`stop` 或作用域销毁**：立即释放常亮锁。
- **暂停或空闲的 `OnDemand` 循环**：当循环处于 `Paused` 或 `OnDemand` 空闲状态（`Idle()` 返回 `true`，且没有待执行的 `Step` 更新或 `MarkDirty` 唤醒/重绘请求）时，在经过 `PausedAwake` 后释放常亮锁。默认值 `0`（或任意非正值）会立即释放，使暂停菜单、标题界面、等待点击的对话界面和结算界面下系统自动锁屏正常工作。
- **无需一直观看的场景（`AllowDisplaySleep`）**：动态背景或应用后方自行活动的场景应设置 `AllowDisplaySleep: true`，循环便不会持有常亮锁。否则只要窗口开着，屏幕就会一直亮着，场景也会一直绘制。屏幕休眠后窗口进入后台，循环随之停止。
- **宽限期（`PausedAwake`）**：可设置 `PausedAwake`（例如 `30 * time.Second`），在暂停、进入空闲或最后一次 `Step` / `MarkDirty` 之后短暂保持亮屏，超时后再释放。
- **恢复与单步推进**：调用 `SetPaused(false)` 会立即重新获取常亮锁（直接将 `Paused` 设为 `false` 或让 `Idle()` 返回 `false` 则在下一帧生效）。暂停期间调用 `Step` 推进更新，或在暂停/空闲的 `OnDemand` 循环上调用 `MarkDirty`，都会在对应更新或绘制期间保持亮屏并重置 `PausedAwake` 计时器。
- **过场动画**：[`cutscene.Player`](cutscene.md) 在播放期间持有自己的显示常亮锁，因此播放过场时暂停底层游戏循环不会导致熄屏。

```go
loop := &gameloop.Loop{
	Rate:        60,
	PausedAwake: 30 * time.Second, // 可选：暂停菜单下的亮屏宽限期
	Update:      stepWorld,
	Draw:        renderWorld,
}
loop.Run(cx)
```

## 手机上的沉浸模式

设置 `Immersive` 后，游戏进行时会隐藏手机的系统栏，进入菜单时再恢复。循环调用 NSGo 的 `mobile.Immersive`：Android 隐藏状态栏和导航栏，从屏幕边缘滑动时会短暂显示；iOS 隐藏状态栏并让主屏幕指示条自动淡出；HarmonyOS 隐藏状态栏、导航栏和导航条。桌面端和 Web 目标会忽略此设置。

```go
loop := &gameloop.Loop{
	Immersive: true,
	Update:    stepWorld,
	Draw:      renderWorld,
}
loop.Run(cx)

// 打开暂停菜单后，下一帧显示系统栏；关闭菜单后再次隐藏。
openMenu := func() { loop.SetPaused(true) }
closeMenu := func() { loop.SetPaused(false) }
```

- 循环运行且未处于 `Paused` 时隐藏系统栏；处于 `Paused`、调用 `stop` 或 `cx` 被销毁时恢复系统栏，因此替换掉游戏视图的菜单页面同样会让系统栏回来。
- 循环在启动或从后台返回时隐藏系统栏，`Immersive` 或 `Paused` 的变化在下一帧生效（若由 `Update` 暂停，则在同一帧生效），且只在状态改变时才向平台发出请求。应用处于后台时，系统栏保持原样。
- 隐藏和显示系统栏可能改变平台报告的安全区边距（例如 HarmonyOS 在系统栏隐藏期间只保留屏幕挖孔区域），因此请用 [`screen.Viewport.SafeGameRectForEnv`](screen.md#移动端-hud-安全区) 布局 HUD，它会随边距变化而更新。
- 同一窗口中的循环共享系统栏：只要有任何设置了 `Immersive` 的循环在进行游戏，系统栏就保持隐藏，直到最后一个这样的循环暂停或结束时才恢复。在上一个场景的循环仍然存活时启动自己循环的场景（例如场景过渡期间），在旧循环被销毁后系统栏仍保持隐藏；下方场景暂停自己的循环时，被推入场景的循环也会让系统栏保持隐藏。以 NSGo 页面或对话框显示的菜单也可以设置 `StatusBar: core.StatusBarSetting{Immersive: core.ToggleOff}`，在显示期间覆盖窗口的设置。

## 使用 nsgotest 测试

`nsgotest` 在虚拟时钟上以确定性的方式运行显示帧（每 16.667 ms 一帧，即每秒 60 帧），因此无需 `time.Sleep` 就能测试游戏循环、`MaxSteps` 卡顿和后台暂停行为。

```go
package mygame_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestLoopSimulation(t *testing.T) {
	updates := 0
	l := &gameloop.Loop{
		Rate:     60,
		MaxSteps: 4,
		Update: func(dt time.Duration) {
			updates++
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l.Run(cx)
		return core.View{}
	})

	// Advance 按帧推进一整秒。
	app.Advance(time.Second)
	if updates != 60 {
		t.Fatalf("got %d updates, want 60", updates)
	}

	// FastForward 在单帧内跨越 500 ms，用来测试 MaxSteps 上限。
	app.FastForward(500 * time.Millisecond)
	if updates != 64 {
		t.Fatalf("got %d updates after hitch, want 64", updates)
	}

	// 进入后台时循环暂停，恢复后不补跑更新。
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	if updates != 64 {
		t.Fatalf("got %d updates while backgrounded, want 64", updates)
	}
}
```
## 退出时保护未保存进度

`save.QuitGuard` 集中处理关闭和退出适配器的判断：没有未保存进度时直接关闭；普通请求有未保存进度时，游戏此刻能保存就先保存（`QuitSave`），否则询问玩家（`QuitAsk`）；强制关闭用 `SaveForced` 尽力保存，即使保存失败也继续关闭（`QuitSaveAndAllow`）。参见[关闭时的未保存进度](save.md#关闭时的未保存进度)。

在游戏窗口的作用域中调用一次 `gameui.GuardQuit`，并传入 `gameui.QuitGuardOptions`。适配器同时处理系统退出请求和窗口关闭按钮，包括 macOS 的关闭按钮。`Ask` 打开游戏自己的确认界面。在同一个作用域中用 `true` 回答表示关闭，用 `false` 回答表示继续游戏。用 `Pause` 在问题显示期间暂停模拟，并将该状态与游戏已有的暂停状态组合。`Report` 可显示或记录保存错误。普通请求保存失败时会打开确认界面，强制退出则在尽力保存后继续。

将 `gameui.QuitConfirmation` 与游戏视图一同挂载。`Open` 读取由 `Pause` 设置的信号，`OnAnswer` 则将选择传给 `Ask` 的应答函数。对话框打开时焦点在「取消」。设置 `Save` 可提供「保存并退出」，也可用 `CanSave` 控制该按钮何时可用。保存失败时，对话框保持打开以便重试。要使用手柄，请在窗口作用域中调用 `gamepad.EnableFocusNavigation`，并在对话框打开期间释放游戏对手柄输入的捕获。用于重开或返回标题画面时，传入相应文案并直接处理 `OnAnswer`。

`Loop.PauseOnLeave` 与 `HandleLeave` 为失去焦点或进入后台时的暂停和保存回调提供统一钩子。

### 固定步长插值

`tilemap.Camera` 会保留上一个固定步的姿态：在每次移动相机的 `Update` 之前调用 `BeginStep`，瞬移或切镜后调用 `ResetInterpolation`，在 `Draw` 中用 `InterpolatedPose(alpha)` 取得要绘制的位置和旋转（旋转沿最短弧插值；`Zoom` 不参与插值）。它不会修改相机，因此模拟状态保持不变。物理体和场景对象目前还不保留上一姿态，需要像[用 alpha 做插值](#用-alpha-做插值)那样手动插值。
