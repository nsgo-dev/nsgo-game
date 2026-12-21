---
title: sessionstats
description: 统计一次游玩过程中的帧时间和内存。
group: 构建与发布
order: 161
---

`github.com/nsgo-dev/nsgo-game/pkg/sessionstats` 不依赖调试覆盖层，可在发布构建中记录帧节奏。把已完成帧的时长传给 `Recorder.Observe`，再读取 `Summary` 获取 p50/p95/p99、最长帧、至少两倍目标间隔的帧数、堆峰值、运行时内存以及 GC 周期与暂停观察值。记录器使用固定环形缓冲，可在发布版本采样。

```go
recorder := sessionstats.New(time.Second / 60)
loop.FrameTime = func(dt time.Duration) { recorder.Observe(dt) }
cx.Effect(func() {
	recorder.SetPaused(cx.Env().Lifecycle() == core.LifecycleBackground)
})
```

`SetPaused(true)` 会排除应用在后台时的帧，因此平台恢复不会被算作游戏卡顿。Cave Run 和 Starburst 都在控制器上暴露记录器，并在无头测试中确认发布安全的摘要已经填充。`Summary` 提供带版本且确定性的 JSON 与 YAML 表示，可用于会话结束时的 analytics 事件或本地诊断报告。

## 事件日志

`EventLog` 是可选启用的 JSON Lines 日志，记录发生在世界坐标上的玩法事件，用于绘制试玩热力图，查看玩家在哪里死亡、拾取物品、停留或卡住。nil 的 `*EventLog` 不记录任何内容，也不分配内存，因此游戏可以保留 `Record` 调用，只在试玩构建中创建日志：

```go
var events *sessionstats.EventLog
if playtest {
	events, err = sessionstats.CreateEventLog(filepath.Join(cx.DataDir(), "playtests"), sessionstats.EventLogOptions{
		SampleEvery: time.Second / 2,
		Sample:      func() (math3d.Vec3, bool) { return player.Pos, player.Alive },
		OnError:     reportError,
	})
}
loop.FrameTime = func(dt time.Duration) { events.Step(dt) }
cx.OnQuit(func(context.Context) { events.Flush() })
cx.Cleanup(func() { events.Close() })

// 玩家死亡的位置：
_ = events.Record("death", player.Pos, map[string]any{"cause": "lava"})
```

`Step` 推进每行记录的游戏时间；设置了 `SampleEvery` 和 `Sample` 时，按该间隔记录 `position` 事件，用于路径和停留分析。日志先缓冲各行，在达到 `FlushBytes`（默认 64 KiB）、调用 `Flush` 和 `Close` 时写出。第一个写入错误只交给 `OnError` 一次，并由遇到它的调用返回，之后日志不再记录。在 Web 上 `DataDir` 为空，可把任意 `io.Writer` 传给 `NewEventLog`。每行都是文档化的[试玩事件日志](formats.md#试玩事件日志)格式，可用 `ReadEvents` 解码，读取 `x`、`y`、`z`、`type`、`session` 和 `t` 列的热力图工具也可直接读取。
