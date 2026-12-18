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
