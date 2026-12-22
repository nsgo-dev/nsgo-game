---
title: gamedebug
description: 在运行中的游戏上显示碰撞体、图表、控制台和变量。
group: 工具与工作流
order: 124
---

`game/pkg/tooling/gamedebug` 为 NSGo 游戏提供开发期调试浮层：快捷键开关的帧耗时柱状图、实时场景/图层检查器，以及世界空间碰撞体与精灵包围盒线框；使用 `-tags release` 构建时全部裁剪为零开销空操作。

它与 NSGo DevTools（`nsgo dev -devtools`）无关：后者是 NSGo 开发服务器为任意 NSGo 应用提供的浏览器页面，本包则绘制在游戏自己的窗口里。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
```

## 日志与崩溃

`go tool nsgo dev` 会把游戏的标准输出和错误输出写入终端。桌面构建使用启动游戏的终端。网页构建中的 `log.Print` 与 JavaScript 错误会显示在浏览器的 DevTools Console 中。打包后的 Apple 应用会把默认 Go 日志器和 NSGo 诊断写入 Apple 统一日志，并以应用的包标识符作为 subsystem。在 macOS 上可在 Console 中按该标识符筛选，或用 `log show --predicate 'subsystem == "<bundle-id>"'` 查询。应用运行时可用 `adb logcat` 查看 Android 输出。

对于游戏内恢复的 panic，请使用 [`gamedebug.Recover`](https://pkg.go.dev/github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug) 或 `RecordPanic`，这样调试浮层和 `game_log_read` 才能保留 panic 报告。传播到进程的 panic 仍会把堆栈写入目标平台的常规输出。[NSGo 运行与调试指南](https://nsgo.dev/zh/docs/debugging/) 介绍 `-target` Go 调试器支持、运行时 profile 以及更多平台细节。

## 接入调试浮层与帧耗时图

通过 `gamedebug.New` 创建 `*Overlay`，用 `WrapLoop` 包装 `gameloop.Loop`，并把 `overlay.View(cx)` 叠放在游戏画布上方：

```go
overlay := gamedebug.New(gamedebug.Options{
	ToggleKey: "F3", // 为空时默认 "F3"
	TargetFPS: 60,   // 帧耗时图的参考线
	LineWidth: 1,
	Console:   gamedebug.NewConsole(), // 提供 pause、step 与 timescale 命令
	Scenes: func() []gamedebug.SceneSnapshot {
		return []gamedebug.SceneSnapshot{
			{
				Name: "world",
				Layers: []gamedebug.LayerSnapshot{
					{Name: "terrain", Space: "world", Objects: 1},
					{Name: "actors", Space: "world", Objects: len(actorsBatch.Sprites)},
					{Name: "hud", Space: "screen", Objects: 3},
				},
			},
		}
	},
})

overlay.WrapLoop(loop)
loop.Run(cx)

return core.View{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Children: []core.Node{
		gameCanvas,
		overlay.View(cx), // 在 -tags release 下返回 nil
	},
}
```

- **`WrapLoop(l)`** 会包装 `l.Update` 和 `l.Draw`，自动计时并调用 `RecordFrame(total, update, draw)` 写入固定容量环形缓冲区 `FrameStats`（`FrameHistory = 120` 帧，每帧零堆分配）。
- **`overlay.Stats()`** 暴露 `FPS()`、`Average()`、`Latest()`、`MaxTotal()`、`Len()`、`At(i)`、`Samples(dst)`、`Reset()` 及 `DrawGraph(d, size, targetFPS)`，方便在其他位置复用统计数据。
- **显示切换**：按下 `ToggleKey`（默认 `"F3"`）或调用 `overlay.Toggle()` / `overlay.SetVisible(true)`。在响应式视图或 `Canvas.Draw` 中读取 `overlay.Visible()` 会自动订阅开关状态。

## 暂停、单步与缩放循环

`WrapLoop` 会记录循环并把它交给 `Options.Console` 挂接的控制台。随后挂载 `overlay.View(cx)` 会在同一作用域上绑定以下默认按键：

| 按键 | 动作 |
| --- | --- |
| `F8`（浏览器中也可用 `Pause`/`Break`） | 暂停或恢复被包装的循环 |
| `F10` | 循环暂停时执行一次固定更新 |
| `-` | 将 `TimeScale` 减半，下限 1/8 |
| `=` 或 `Shift+=` | 将 `TimeScale` 翻倍，上限 4 |

通过 `Options.PauseKey`、`StepKey`、`SlowerKey` 和 `FasterKey` 可以重绑任意一个。按键会等待循环被包装：在 `WrapLoop` 之前挂载的浮层不会占用游戏的任何按键，且循环运行中单步键不会排入任何更新。暂停控制同时绑定 `F8` 与 `Pause`/`Break`：NSGo 只在浏览器中把 Pause/Break 键命名为 `pause`，原生 macOS、Windows、Linux 的键位表不给它命名，而 `F8` 在每个目标上都有名字（顶排是媒体键的 Mac 需按住 `Fn` 或启用标准功能键）。加速控制同时绑定 `=` 与 `Shift+=`：浏览器把 Shift+Equal 报成按住 Shift 的 `+` 键，这个组合无法用绑定名表达，而不按 Shift 的 `=` 在每个目标上都有名字。没有 Pause/Break 键的键盘，以及 `F10` 是媒体键的 Mac，改用面板按钮或控制台命令。面板会显示 `Paused` 或 `Running` 及当前缩放，并提供 `Pause`/`Resume`、`Step`、`Slower`、`Faster` 按钮，触摸屏或鼠标可驱动同样的控制；面板其余部分会把按压透传给游戏。

控制台通过同一个 `WrapLoop` 获得 `pause`、`step`、`timescale` 内建命令：

```text
pause              暂停或恢复循环
pause off          恢复运行，pause on 则暂停
step 3             暂停时排队三次固定更新
timescale 0.5      设为半速；timescale 打印当前缩放，0 重置为 1x
```

`pause` 调用 `Loop.SetPaused`（包括 `OnPause`）；`step [n]` 为下一显示帧排队 `Loop.Step(n)`，循环运行中会拒绝执行；`timescale <x>` 调用 `Loop.SetTimeScale`。[#1498](https://github.com/nsgo-dev/nsgo-game/issues/1498) 加入了这些按键、按钮和命令，Cave Run 与初始模板都挂接了调试浮层和控制台。

## 控制台表达式

`Console` 会基于所有已注册的可调参数（包括 `player.hp` 这类带点号的名称）以及通过 `Console.RegisterFunc` 注册的游戏函数，用 [expr](expr.md) 求值表达式：

```text
eval player.hp * 2
eval clamp(speed * 1.5, 0, 50)
set speed base_speed * 1.5
set god_mode !god_mode
```

`eval <expression>` 打印求值后的数字、布尔或字符串结果；`set <var> <expression>` 会先检查结果类型与可调参数范围，再更新变量。语法、类型或未知名称错误会返回带列号的 `*expr.ParseError`，并保持可调参数不变。在 `-tags release` 下，`Console.RegisterFunc` 和 `Console.Exec` 编译为空操作。

## 启动计时

在开发构建中，`gameloop.Loop` 会记录首次更新和首次绘制回调完成的时间，`assets.Group` 会记录首个完成加载的资源组耗时。当玩家输入首次可以影响游戏状态时，调用 `gamedebug.MarkPlayable()`。每个里程碑在每个进程中只记录一次：

- 在原生平台上，各里程碑从 Go 包初始化开始计时。
- 在 Web 端，当浏览器提供 `performance.timeOrigin` 与 `performance.now()` 时，各里程碑从页面导航起点开始计时，从而包含 `.wasm` 下载与编译耗时；`GoInit` 记录 Go 包初始化的时刻，同时每个里程碑还会发出对应的浏览器 `nsgo:*` 性能标记（`nsgo:go-init`、`nsgo:first-update`、`nsgo:first-draw`、`nsgo:first-group`、`nsgo:playable`）。

调用 `gamedebug.StartupTimings()` 可读取各里程碑的耗时与记录状态。调试浮层以毫秒显示相同数据，`game_perf_readout` 在 `startup` 字段中返回它们（`origin`、`go_init_ms`、`first_update_ms`、`first_draw_ms`、`first_group_name`、`first_group_load_ms`、`playable_ms`），并且在首次绘制与 `MarkPlayable()` 都完成后，标准日志会输出一条 `game startup: ...` 汇总日志。

使用 `-tags release` 构建时，启动计时会编译为空操作。关于发布版 Web 构建的 CI 启动预算检查，参见[启动时间预算](package-size-budgets.md#启动时间预算)。

## 绘制碰撞体与精灵包围盒线框

在 `core.Canvas.Draw` 中保持相机/视口变换生效时绘制调试线框。`ShapeOverlay` 会自动将 `LineWidth` 除以当前绘制变换的缩放比例，确保任意相机缩放下线宽始终均匀：

```go
d.Save()
cam.Apply(d)
worldScene.Draw(d)

// 仅在浮层可见时执行，并自动让画布订阅开关切换
overlay.DrawShapes(d, func(s *gamedebug.ShapeOverlay) {
	s.DrawBox(d, playerBounds, core.RGB(0x22c55e))
	s.DrawCircle(d, aggroX, aggroY, aggroRadius, core.RGB(0xf59e0b))
	s.DrawBatchBounds(d, actorsBatch, core.RGB(0x38bdf8))
})
d.Restore()
```

也可以直接调用 `*Overlay` 上的快捷方法：`DrawBox`、`DrawCircle`、`DrawSpriteBounds` 与 `DrawBatchBounds`。

`DrawFighterBoxes(d, fighter, hurt, hit)` 描画 [framedata](framedata.md) `Fighter` 在当前帧生效的受击框和攻击框，攻击框在上，并按角色朝向镜像：

```go
overlay.DrawFighterBoxes(d, p1, core.RGB(0x38bdf8), core.RGB(0xef4444))
```

## 绘制统计

可以通过 `gamedebug.DrawCounter` 自动统计每帧的绘制提交与合批中断原因，也可以通过 `Options.DrawStats` 或 `SetDrawStats` 手动上报。浮层会显示一行 `Draw: N calls · N sprites · N batches`，三角形数或顶点数不为零时再追加 `· N tris · N verts`；当 `DrawCounter` 记录到合批中断原因时，下方还会按次数降序显示一行 `breaks: mirror 50, lone 3`：

1. **通过 `Options.DrawCounter` 自动统计**（稳态每帧零分配，`-tags release` 下编译为空操作）：创建一个 `gamedebug.DrawCounter`（即 `sprite.DrawCounter` 的类型别名），挂载到 `sprite.Batch.Stats`、`tilemap.Tilemap.Stats`、`particles.Emitter.Stats` 或 `scene.Scene.Stats`（会自动传递给场景中的瓦片地图、精灵批次与 Y-sort 瓦片），每帧开始绘制前调用一次 `counter.Reset()`，并把 `DrawCounter: &counter` 传入 `gamedebug.Options`。Starburst 和 Cave Run 在开发构建中默认启用了该计数。
2. **通过 `Options.DrawStats` 拉取**：一个 `func() gamedebug.DrawStats`，浮层每次刷新时调用。
3. **通过 `overlay.SetDrawStats(stats)` 推送**：在 `Options.DrawStats` 与 `Options.DrawCounter` 均为 nil 时使用，每帧绘制完成后调用一次。

```go
var drawCounter gamedebug.DrawCounter
worldScene.Stats = &drawCounter
sparks.Stats = &drawCounter

overlay := gamedebug.New(gamedebug.Options{
	DrawCounter: &drawCounter,
})

// 在 Canvas.Draw 回调中：
drawCounter.Reset()
worldScene.Draw(d)
```

`DrawCounter.Reasons` 记录的中断原因使用 `sprite.Break*` 名称：`tint`、`blend`、`mask`、`effect`、`mirror`、`unevenScale`、`alphaChange`、`lone` 以及 `imageChange`（多图块集或图片集合瓦片层切换图片时）。自定义绘制代码也可以直接调用 `Atlas(n)`、`Single(reason)`、`Layer()` 或 `Break(reason)` 汇入同一个计数器。

`overlay.DrawStats()` 返回当前汇总计数，`overlay.DrawBreaks()` 返回非零中断原因快照，`overlay.DrawCounter()` 返回挂载的计数器，`overlay.HasDrawStats()` 表示是否设置了任意来源；都未设置时不显示这一段。[`game/mcp`](mcp.md) 的 `game_perf_readout` 报告同一组计数与 `draw_breaks` 映射。

## 命名监视器

使用 `Monitors` 记录能解释长期帧耗时趋势的计数器（例如未销毁的实体、堆积的粒子、活跃的物理刚体、每秒网络带宽或游戏自定义计数器）。每个 `Overlay` 都自带一个 `Monitors` 注册表，可通过 `overlay.Monitors()` 获取（也可通过 `Options.Monitors` 传入自定义实例）。`RecordFrame` 每帧以零稳态分配对每个回调采样一次；若 `Profiler` 正在录制追踪，还会把每个监视器的最新值作为 Chrome/Perfetto 计数器事件（`"ph": "C"`）写入追踪：

```go
overlay := gamedebug.New(gamedebug.Options{})
monitors := overlay.Monitors()
gamedebug.MonitorEntities(monitors, world)
gamedebug.MonitorParticles(monitors, func() []*particles.Emitter { return emitters })
gamedebug.MonitorPhysics(monitors, physWorld)
netdebug.MonitorNet(monitors, serverWorld.Stats)
monitors.Add("game/enemies_alive", "count", func() float64 { return float64(enemiesAlive) })
```

内置注册辅助函数提供稳定且按前缀分组的监视器名称（同时导出为 `MonitorName*` 常量）。三个 `net/` 辅助函数位于 `pkg/tooling/gamedebug/netdebug`，因此不使用 netplay 的游戏以及所有发布构建都不会链接它：

- **`MonitorEntities(m, world)`**：`entities/alive`（`count`）
- **`MonitorParticles(m, emitters)`**：`particles/active`（`count`）、`particles/emitters`（`count`）
- **`MonitorPhysics(m, world)`**：`physics/bodies`（`count`）、`physics/triggers`（`count`）
- **`MonitorRigidPhysics(m, world)`**：`physics/rigid_bodies`（`count`）、`physics/rigid_awake`（`count`）、`physics/joints`（`count`）
- **`MonitorPhysics3D(m, world)`**：`physics3d/bodies`（`count`）、`physics3d/awake`（`count`）
- **`netdebug.MonitorNet(m, stats)`**：`net/bytes_sent`（`bytes`）、`net/bytes_per_tick`（`bytes/tick`）、`net/packets_sent`（`count`）、`net/snapshots_sent`（`count`）、`net/snapshots_deferred`（`count`）
- **`netdebug.MonitorNetBandwidth(m, netMon)`**：`net/bytes_out`（`bytes/s`）、`net/bytes_in`（`bytes/s`）、`net/packets_out`（`packets/s`）、`net/packets_in`（`packets/s`）
- **`netdebug.MonitorRollback(m, stats)`**：`net/rollbacks`（`count`）、`net/rollback_depth`（`frames`）、`net/mispredictions`（`count`）、`net/desyncs`（`count`）

`monitors.Series()` 返回按注册顺序排列的快照（包含最新值和按时间顺序排列的采样），`monitors.Get(name)` 查询单个序列，`monitors.Reset()` 清空采样但保留注册。监视器回调每个记录帧执行一次，应返回标量且不修改游戏状态或分配堆内存。[`game/mcp`](mcp.md) 的 `game_perf_readout` 会包含各监视器的最新值，`game_perf_monitor` 返回单个序列的历史采样，[编辑器性能分析器面板](editor.md#性能分析器面板与帧耗时条912)在 **监视器（Monitors）** 标签页中绘制它们，并在导出追踪时写入计数器事件。使用 `-tags release` 时注册表、内置辅助函数及采样都会编译为空操作。

## 音频发声与并发状态

在 `gamedebug.Options` 中传入 `Sound: mixer` 后，浮层 HUD 会显示当前活跃/淡出中的发声数与全局发声预算、各并发分组的活跃数，以及正在闪避的总线增益。`overlay.Sound()` 返回挂载的 `*sound.Mixer`，[`game/mcp`](mcp.md) 的 `game_sound_readout` 读取的是同一份快照。

## 重置读数

- `overlay.ResetStats()` 清空帧耗时环形缓冲区和已推送的绘制统计，并刷新 HUD。`Options.DrawStats` 回调会继续提供数值。
- `GCMonitor.Reset()` 清空 GC 帧历史、卡顿计数、停顿峰值和每帧分配均值，并重新读取运行时计数器，下一帧从此刻开始计量（见 [GC 与帧分配预算](gc-and-allocations.md)）。
- `Profiler.Reset()` 清空每个计时区间累积的耗时和历史。区间名保留原有 ID，因此跨越重置仍未结束的区间会计入它自己的名字；通过 `StartRecording` 开始的追踪录制会继续进行，已录制的事件也会保留。
- `Overlay.NoteFrameGPU(d)` 将当前帧测得的 GPU 执行耗时（例如来自 [`render3d.GPUTimer.TotalDuration`](render3d.md#渲染统计gpu-计时与-gpu-预算)）附加到下一次 `RecordFrame` 采样中，使 `FrameSample.GPU` 与 `game_perf_readout` 历史记录可在 CPU 耗时旁上报 `gpu_ms`；`Profiler.RecordGPUPass(label, dur)` 与 `RecordGPUPassWithDraws(label, dur, drawCalls)` 会以零稳态分配把 GPU 渲染通道耗时写入实时帧区间，并在录制期间写入 `WriteChromeTrace` 的独立 `"GPU"` 轨道。两者在 `-tags release` 下均编译为空操作。
- `Profiler.FrameSpans(frame)` 与 `SpikeFrameSpans()` 返回单帧在同一时间轴上的嵌套 CPU 计时区间与 GPU 通道，可取最新帧（`frame <= 0`）、`FrameSpanSummaries()` 列出的帧号，或保留帧中最慢的一帧。最近 `FrameHistory` 帧无需 `StartRecording` 即会保留，更早的帧返回 `Frame` 为零的结果；`Reset` 清空它们后，在下一帧结束前由 `StartRecording` 录制作答。[`game/mcp`](mcp.md) 的 `game_perf_frame_spans` 与编辑器的 **Flamegraph** 标签页读取的就是它们。
- `Monitors.Reset()` 清空所有监视器的采样历史，同时保留已注册的序列。

[`game/mcp`](mcp.md) 的 `game_perf_reset` 会依次调用这四者。

## 场景检查器

提供实时场景结构有两种方式：

1. **拉取模式（`Options.Scenes`）**：若回调中读取了 NSGo signal，检查器会自动响应式刷新；否则随帧记录以及手动调用 `overlay.RefreshScenes()` 时刷新。
2. **推送模式（`overlay.SetScenes(snapshots)`）**：当 `Options.Scenes` 为 nil 时，立即更新检查器列表。

## AI 检查器与转向可视化

在调试浮层中实时查看选定智能体的 [`game/ai`](ai.md) 行为树（高亮当前运行路径）或 [`game/flow`](flow.md) `Machine` 当前状态与有界转换历史：

```go
overlay := gamedebug.New(gamedebug.Options{
	AI: func() gamedebug.AISnapshot {
		return gamedebug.BehaviorTreeSnapshot("guard-1", guardInspector)
	},
})

// 或按需推送快照（支持行为树、状态机或同时显示）：
overlay.SetAI(gamedebug.StateMachineSnapshot("boss", bossFSM))
```

- **拉取（`Options.AI`）或推送（`SetAI` / `ClearAI` / `RefreshAI`）**：与 `Scenes` 机制一致，随帧记录刷新，或当 `Options.AI` 读取 NSGo signal 时自动响应式刷新。
- **多个智能体（`Options.AIs` 或 `SetAIs`）**：提供所有智能体的快照，供 [`game/mcp`](mcp.md) 的 `game_ai_snapshot` 与编辑器远程 **AI** 标签页使用。除非 `Options.AI` 或 `SetAI` 提供了自己的快照，浮层面板显示最近一次 `SetAIs` 的第一个智能体，`SetAIs(nil)` 会将其清除。
- **黑板**：`BlackboardSnapshot(bb)` 按键名排序捕获 `ai.Blackboard` 的键值，`BehaviorTreeBlackboardSnapshot(agent, inspector, bb)` 将其与行为树遍历结果合在一起。
- **转向调试绘制**：在 `core.Canvas.Draw` 保持相机变换生效时，调用 `overlay.DrawSteering`（或 `ShapeOverlay` 上的 `DrawSteering`、`DrawVector`、`DrawPath`、`DrawTarget`）绘制 2D 转向智能体的半径、当前速度、期望速度、目标准星与路点路径：

```go
overlay.DrawSteering(d, gamedebug.SteeringDebug{
	Agent:           agent,
	DesiredVelocity: desiredVel,
	Target:          targetPos,
	HasTarget:       true,
	Path:            waypoints,
	WaypointIndex:   followState.Index,
	VelocityScale:   0.5,
})
```

在 `-tags release` 构建下，所有 AI 检查面板与转向绘制辅助函数都会编译为零开销空操作，不会链接进发布包。

## 玩法调试器与系统分类

在 `*Overlay` 上注册各玩法系统的 `gamedebug.Category`（通过 `Options.Categories` 或 `overlay.RegisterCategory`），即可在调试浮层中实时查看当前拾取实体的各系统状态，并可选通过 `gamedebug.CategoryDrawer` 在世界空间绘制调试图形：

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/categories"
)

overlay := gamedebug.New(gamedebug.Options{
	VLog: vlog,
	PickedEntity: func() string { return pickedID },
	Categories: []gamedebug.Category{
		categories.Ability(lookupCaster),
		categories.Stats(lookupSheet),
		categories.Perception(lookupPerception),
		categories.NavAgent(lookupNavAgent),
	},
})

// 在触屏设备上，WrapView 会监听三指轻点以切换浮层显示
// （也可以在自定义的 OnTouch 回调中调用 overlay.HandleTouch(ev)）。
return overlay.WrapView(cx, gameCanvas)
```

- **内置分类（`pkg/tooling/gamedebug/categories`）**：提供 `Ability`（`*ability.Caster`）、`Stats`（`*stats.Sheet`）、`Perception`（`*ai.Perception`，同时绘制视野锥、听觉圆和记忆目标）、`Perception3D`（`*perception3d.Perception`）、`NavAgent`（`*pathfind.NavAgent`，同时绘制路径、碰撞半径、速度矢量与目标准星）和 `NavAgent3D`（`*pathfind3d.NavAgent`）。将这些适配器放在独立子包中，避免 `pkg/tooling/gamedebug` 把技能、属性或导航包强行拉入未使用它们的游戏。
- **自定义分类**：实现 `gamedebug.Category`（`Name() string`、`Snapshot(entity string) []Field`）以及可选的 `gamedebug.CategoryDrawer`（`Draw(entity string, d *core.Drawing)`），再通过 `overlay.RegisterCategory(cat)` 注册并在世界画布绘制回调中调用 `overlay.DrawCategories(d)`。
- **触屏设备打开方式**：用 `overlay.WrapView(cx, child)` 包裹游戏视图（或把触摸事件转发给 `overlay.HandleTouch(ev)`），除了键盘 `ToggleKey`（默认 `F3`）之外，三指轻点也能打开或关闭调试浮层。

## 可视化日志

`*VLog` 保存玩法系统做出的决策历史：敌人几秒前为什么选了那条路径，在绘制它的那一帧过去之后依然可查。每条记录都带有产生时的固定步与所属实体：

```go
vlog := gamedebug.NewVLog(4096) // 条目与形状各保留的数量；写满后丢弃最旧的

vlog.Logf(step, "enemy-3", "ai", gamedebug.VLogWarn, "path blocked, attempt %d", attempt)
vlog.Line(step, "enemy-3", a, b)
vlog.Arrow(step, "enemy-3", from, to)
vlog.Circle(step, "enemy-3", center, radius)
vlog.Box(step, "enemy-3", minPt, maxPt)
vlog.Path(step, "enemy-3", [][3]float32{{0, 0, 0}, {4, 0, 2}, {6, 0, 8}})
vlog.Text(step, "enemy-3", pos, "blocked")
vlog.Snapshot(step, "enemy-3", statsCategory) // 任意 gamedebug.Category
```

- **`Category`** 是系统用来描述单个实体的接口：`Name()` 与 `Snapshot(entity) []Field`。`Snapshot` 把这些字段记成该分类名下的一条 `info` 条目。
- **查询与绘制**：`Entries(entity, category, from, to)`、`FilterEntries(entity, category, level, from, to)`、`Shapes(entity, from, to)`、`Entities()`、`Categories()` 和 `StepRange()` 按记录顺序返回结果；筛选项为空时匹配全部，`to == 0` 表示没有上界。`ShapeOverlay.DrawVLogShapes` 和 `Overlay.DrawVLog` 可把记录的形状绘制到 `*core.Drawing`。
- **JSON Lines 读写**：`WriteJSONL(w)` 把日志存为确定的 JSON Lines：先是表头 `{"format":"gamedebug.vlog","version":1}`，随后每个条目一行 `{"type":"entry",...}`、每个形状一行 `{"type":"shape",...}`（形状支持可选的 `category`、`radius`、`text` 与 `color` 字段）。`ReadVLog(r)` 与 `VLog.LoadJSONL(r)` 负责读回，缺少或无法识别的表头、未知的记录类型或级别、未知字段都会被拒绝。
- **编辑器可视化日志面板与滚动回放**：运行模式的滚动回放（`SavePlayRollingReplay` / `AddPlayMark`）在 `Editor.PlayVLog()` 存在记录时，会自动在 `<scene>-<frame>.replay.yaml` 旁保存同名的 `<scene>-<frame>.vlog.jsonl`。打开底部停靠的**可视化日志**面板（`CmdVisualLog`），即可按名称搜索实体、按分类和级别筛选，并前后拖动步数时间线，在暂停的视口上重绘对应步数的调试形状。连接 MCP 后，`game_vlog_read` 读取实时游戏日志，编辑器 MCP 工具 `visual_log_query` 与 `visual_log_scrub` 可查询并拖动面板时间线。

`VLog` 可以并发使用。在 `-tags release` 下，`VLog`、`categories` 与玩法调试器的所有方法都编译为零开销空操作，`Snapshot` 不会调用分类，`ReadVLog` 与 `LoadJSONL` 返回错误，发布二进制不会链接可视化日志或浮层代码。

## 在发布构建中彻底裁剪

使用 `release` 构建标签时，发布包会裁剪掉 `pkg/mcp`、`pkg/tooling/gamedebug`、`pkg/tooling/hotreload`、`pkg/tooling/devstate` 以及物理与 AI 的调试绘制代码：

- **`game release` 以及场景编辑器的导出面板 / 构建与发布界面**会自动为 `nsgo build` 传入 `GOFLAGS=-tags=release`，并且 `game release` 会在构建完成后校验桌面端二进制，若缺少 `release` 标签或链接了仅限开发期的调试符号则直接失败。
- **直接运行 `nsgo build -release`（以及 `-channel store` / `-channel steam`）** 会自动应用 `nsgo.yaml` 中的 `build.release_tags: [release]`（所有项目模板均已默认配置），且不影响 `nsgo dev` 与 `nsgo test`。若项目未配置 `build.release_tags` 或直接运行 `go build`，可显式传入 `release` 标签：

```sh
go tool nsgo build -release -target macos,windows,linux,web
GOFLAGS=-tags=release go tool nsgo build -target macos,windows,linux,web
go build -tags release ./...
```

不要把 `release` 写进 `nsgo.yaml` 的 `build.tags`：NSGo 会把 `build.tags` 应用到包括 `nsgo dev` 和 `nsgo test` 在内的所有 `go` 命令上，导致开发期运行与测试也失去调试浮层。

启用 `-tags release` 后，`gamedebug.Enabled()` 返回 `false`，`Overlay.View(cx)` 返回 `nil`，`Overlay`、`FrameStats` 和 `ShapeOverlay` 的所有方法均替换为空实现，浮层 UI、帧耗时图与线框绘制代码不会被链接进发布包。

## 网络检查面板

传入 `Options.Net func() NetSnapshot`（或通过 `Overlay.SetNet` 推送快照）可在调试浮层中显示实时网络面板，展示各通道与各对等端的字节/秒与包/秒速率、来自 `netplay.LinkReporter` 的对等端 RTT 与丢包率（`HasLink` 为 true 时的 `NetPeerStats.Link`）、传输层的收件箱计数器（`NetSnapshot.Inbox`，即 `netplay.InboxStats` 的副本）（并在出现不可靠丢包、可靠拒收或可靠积压告警时高亮），以及最近解码的线协议消息类型。

如需在不增加每帧堆分配的前提下驱动该面板，可用 `pkg/tooling/gamedebug/netdebug` 的 `netdebug.NewNetMonitor` 包装 `netplay.Transport` 并在每帧调用 `SampleFrame(dt)`：

```go
netMon := netdebug.NewNetMonitor(12)
transport = netMon.Wrap(transport)

overlay := gamedebug.New(gamedebug.Options{
	Net: netMon.Snapshot,
})
```

`NetMonitor` 使用 `pkg/online/netplay/wire` 生成的编解码器解码到复用的结构体缓冲区中，因此稳态下的收发观测、速率采样以及 `Overlay.RecordFrame` 均为零堆分配。在 `-tags release` 构建下，`NewNetMonitor` 返回空实现，`Wrap` 直接返回原始传输。快照类型（`NetChannel`、`NetPeer`、`NetLinkStats`、`NetInboxStats`）与 netplay 中对应的类型一一对应，因此 `gamedebug` 本身从不导入 netplay。`NetMonitor` 不会填写 `NetPeerStats.State`（如 `"connected"`）与 `NetSnapshot.Replication`（`NetReplicationStats`：实体、快照、增量、字节与回滚计数）；由你的会话与复制代码填入后，它们会出现在 [`game/mcp`](mcp.md) 的 `game_net_snapshot` 与编辑器远程 **Network** 标签页中。

浮层的暂停、单步与时间缩放控制见[暂停、单步与缩放循环](#暂停单步与缩放循环)。

## 跟踪资源内存

`MemoryTracker.OnBudget` 可选地在组或总量首次越过配置预算时收到一次快照。使用量回到限制以下并再次越过时会再次回调，因此浮层和遥测可以报告每次内存压力，而不会拒绝加载。

`MemoryTracker.Assets()` 按占用从大到小列出所有组中跟踪的资源及其 `MemoryDomain`（图像、图集以及 `.glb`、`.ktx2` 等 GPU 侧文件为 `"vram"`，其余为 `"ram"`）。[`game/mcp`](mcp.md) 的 `game_perf_memory_assets` 与编辑器的逐资源内存表读取的就是它。

## 确定性影片帧

`RecordMovie(cx, loop, opts)`（以及返回带 `Wait`、`Stop`、`Done` 与 `Status` 的 `*MovieSession` 的 `StartMovie`）会暂停 `loop` 的实时时钟，每个输出帧精确推进 `loop.StepRate() / opts.FPS` 次固定更新（不能整除时拒绝），等待本帧捕获与落盘完成后才开始下一帧，并通过 `os.Root` 向 `opts.Dir` 写入 `frame-000001.png` 图像序列以及确定性的 `movie.yaml` 清单。即使渲染比实时更慢也绝不丢帧；录制结束或调用 `stop()` 时会恢复循环原有的 `Paused` 状态。

```go
if opts, ok, err := gamedebug.DevMovieOptions(); err == nil && ok {
	opts.Seed = seed
	stop, err := gamedebug.RecordMovie(cx, loop, opts)
	if err != nil {
		return err
	}
	cx.Cleanup(func() { _ = stop() })
}
```

- **捕获来源**：设置 `MovieOptions.Capture` 为每帧返回 `*image.RGBA`（可配合 `MovieOptions.BeforeCapture` 在引擎 goroutine 上先快照状态再在后台光栅化），或在传入活跃 `*core.Scope` 时留空，默认通过 `cx.Capture` 捕获 `MovieOptions.Target`（或所属绘制表面）。
- **音频**：提供 `MovieOptions.Audio`（例如从 [`sound.SoftwareMixer`](sound.md) 离线拉取）以及 `AudioSampleRate`、`AudioChannels`，即可按每帧精确采样数拉取音频并在同目录写入 `audio.wav`（清单中记录 `audio: audio.wav`）。`Audio` 为空时仅输出视频并在 `movie.yaml` 中明确标注 `audio: video-only`。
- **清单（`movie.yaml`）**：第 1 版确定性 YAML，解析时拒绝未知字段（`ParseMovieManifest`、`EncodeMovieManifest`、`LoadMovieManifest`），记录 `version`、`fps`、`rate`、`frames`、`steps`、`size`（`width`、`height`）、`seed`、可选 `replay` 与 `audio`（写入 `audio.wav` 时附带 `audioSampleRate` 与 `audioChannels`）。
- **命令行、MCP 与编辑器**：可通过 `go tool game dev -movie out/ -fps 60 [-frames 600] [-replay run.replay.yaml]`（由 `DevMovieOptions` 读取）、MCP 工具 [`game_movie_start` / `game_movie_stop`](mcp.md)，或在编辑器运行控制栏点击**录制视频**调用同一录制逻辑。
- **编码为 MP4**：视频编码交由外部工具（如 `ffmpeg`）完成：

```sh
# 仅视频
ffmpeg -framerate 60 -i out/frame-%06d.png -c:v libx264 -pix_fmt yuv420p trailer.mp4

# 配置了 MovieOptions.Audio 并生成 audio.wav 时合并音轨
ffmpeg -framerate 60 -i out/frame-%06d.png -i out/audio.wav -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest trailer.mp4
```

在 `-tags release` 构建下，`RecordMovie` 与 `StartMovie` 返回不可用错误，`DevMovieOptions` 返回 `false`。

## 运行时性能分析

`StartCPUProfile`、`StopCPUProfile`、`ProfileCPU`、`WriteHeapProfile`、`ProfileHeap` 与 `Summarize` 暴露了 Go 运行时的 CPU 采样与堆分析能力（`runtime/pprof`），无需手动插桩即可按函数定位热点与内存分配点：

- **`StartCPUProfile(w)` / `StopCPUProfile()`** 将 Go 采样的 CPU profile 持续写入 `w` 直到停止；**`ProfileCPU(duration)`** 在限定时长内采样并返回原始 pprof 字节。同一进程内同时只能运行一个 CPU profile，并发发起的第二次调用会返回 `ErrCPUProfileActive`。
- **`WriteHeapProfile(w)` / `ProfileHeap()`** 会先执行 `runtime.GC()` 以刷新存活对象统计，再写出同时包含 `inuse_*` 与 `alloc_*` 采样类型的标准堆 profile。
- **`Summarize(profile, top)`** 使用 `github.com/google/pprof/profile` 解析 CPU 或堆 pprof 字节，返回确定性的 `ProfileSummary` 函数列表，包含 `Flat`、`FlatPct`、`Cum`、`CumPct` 以及 `File`/`Line`/`Location`（`file:line`）；堆分析还附带 `InuseBytes` 与 `AllocBytes` 明细。
- **WebAssembly（`js`、`wasip1`）**：`StartCPUProfile` 与 `ProfileCPU` 会明确返回 `ErrCPUProfileUnsupported`（提示 WebAssembly 不支持 CPU 采样），而不会静默失败。
- **发布构建（`-tags release`）**：所有运行时性能分析函数都会编译为零开销空操作，不链接 `github.com/google/pprof/profile`。

## 3D 帧调试器

`render3d.FrameCapture` 与 `render3d.Resources()` 在帧耗时与内存计数之外补充了逐通道、逐绘制调用的 3D 帧调试器：

- **GPU 调试分组**：`render3d` 与 `scenemodel` 通过 NSGo `gpu` 的 `PushDebugGroup`/`PopDebugGroup` 为每个渲染通道和绘制分组打标（`render3d.shadows`、`render3d.sky`、`render3d.opaque`、`render3d.transparent`、`render3d.post.*`、`render3d.viewport`），让 Xcode 与 RenderDoc 等外部抓帧工具直接显示可读层级，在发布构建下零开销。
- **单帧捕获（`render3d.FrameCapture`）**：将 `*render3d.FrameCapture` 挂载到 `ViewportRenderer`、`PostStack3D` 或 `scenemodel.Renderer` 并调用 `Arm(opts)` 即可捕获下一帧。提交后调用 `FinishFrame(dev)` 会通过 `Device.ReadTexture` 回读降采样后的通道目标 PNG 缩略图（默认限制在 `256 × 144`，上限 `512 × 512`），附带 `render3d.Resources()` 的实时 GPU 资源快照并自动解除武装。设置 `FrameCaptureOptions.MaxDraws` 可在第 `N` 次绘制后停止提交 GPU 绘制调用（"绘制至此处"拖动），同时在树中标出被跳过的绘制。
- **实时 GPU 资源（`render3d.Resources()`）**：按字节大小降序确定性列出当前存活的 GPU 纹理、缓冲与管线，包含 `Label`、`Kind`（`texture`、`buffer` 或 `pipeline`；管线的 `Bytes` 为 0，且无 `Format`）、`Bytes`、`Format` 与 `Owner`（`mesh`、`material`、`texture`、`shadow_map`、`shadow_atlas`、`post_target`、`render_target` 等），其纹理与缓冲字节总和与 `RenderStats.TextureBytes`、`RenderStats.BufferBytes` 精确相等。
- **编辑器性能分析器帧调试标签与 MCP**：打开性能分析器面板的**帧调试**标签，可浏览通道与绘制树、预览每个通道的渲染目标、使用**绘制至此处**逐步回放绘制调用并按大小排查 GPU 显存占用。智能体可通过编辑器 MCP 工具 [`game_frame_capture`](mcp.md) 获取相同的 JSON 数据与通道 PNG 缩略图。
- **发布构建（`-tags release`）**：`render3d.FrameCapture` 会编译为零开销空操作（`render3d.FrameCaptureEnabled() == false`），完全跳过 PNG 回读。
