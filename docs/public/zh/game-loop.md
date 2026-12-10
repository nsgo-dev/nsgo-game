---
title: 主循环与场景
description: 以固定步长推进游戏，缩放到任意窗口，并切换场景。
group: 核心概念
order: 17
---

游戏是一个组件：它运行固定步长循环，并绘制到一个视图中。`Update` 每一步都让游戏前进相同的时间，`Draw` 让视图重新绘制。

```go
frame := core.NewSignal(cx, 0)
loop := &gameloop.Loop{
	Rate:   60,
	Update: func(dt time.Duration) { world.step(dt) },
	Draw:   func(alpha float64) { frame.Update(func(n int) int { return n + 1 }) },
}
loop.Run(cx)
```

- 只在 `Update` 中改变游戏，这样它在 60 Hz、120 Hz 的显示器和测试中表现一致。
- 应用进入后台时，循环会自动暂停。

## 在任意屏幕上以同一尺寸绘制

给游戏一个虚拟分辨率，由 `Viewport` 缩放到窗口：

```go
vp := screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}
view := core.Canvas{
	Draw: func(d *core.Drawing, window core.Size) {
		frame.Get()
		vp.Draw(d, window, func(d *core.Drawing, _ core.Size) { gameScene.Draw(d) })
	},
}
```

## 组织绘制内容

`Scene` 按顺序绘制各层。世界层随相机移动，屏幕层固定不动：

```go
sc := scene.NewScene(cam)
actors := sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 10))
actors.AddBatch(actorBatch)
```

菜单、设置和输入框仍使用游戏视图之上的普通 NSGo 视图，它们自带原生文字、输入法和屏幕阅读器支持。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [Loop](loop.md) | 以固定频率更新、按显示器频率绘制，支持暂停、慢动作和无头运行。 |
| [screen](screen.md) | 把虚拟分辨率适配到任意窗口，处理安全区、全屏和方向。 |
| [scene](scene.md) | 世界层与屏幕层、点击检测、场景栈和转场。 |
