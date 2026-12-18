---
title: 测试与编程智能体
description: 无窗口测试游戏，找出两次运行的差异，并让智能体试玩。
group: 工具与工作流
order: 116
---

游戏可以在 Go 测试中无窗口运行。启动它，推进时间，再读取它绘制的内容：

```go
func TestMenuOpens(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(360, 640))
	app.Advance(time.Second / 60)
	app.Find("text:Play")
}
```

用 NSGo 的工具运行测试和检查，不要直接用 `go test` 或 `go vet`：

```sh
go tool nsgo test ./...
go tool nsgo check
```

## 找出两次运行的差异

固定步长加上带种子的 [`random.Stream`](determinism.md)，让每次运行都可重现。用 [replay](replay.md) 录制一局，用 [statedump](statedump.md) 写出两次的状态，再逐行比较。

## 与编程智能体协作

安装[智能体技能](agent-skill.md)，让智能体了解命令和文件格式，再把它连接到编辑器：

```sh
bunx skills add nsgo-dev/nsgo-game
go tool game mcp install
```

要让它看到并操作运行中的游戏，把 [mcp](mcp.md) 加入游戏。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [测试游戏](testing.md) | 在 Go 测试中步进游戏、回放输入并比较画面。 |
| [gametest](gametest.md) | 在测试中驱动游戏，并把画面与基准图比较。 |
| [自动化试玩（Playtest）](playtest.md) | 让机器人用多组种子试玩，并对照目标检查结果。 |
| [replay](replay.md) | 把一局的输入录制到文件，并逐步回放。 |
| [确定性指南](determinism.md) | 让游戏在每台机器上运行一致，用于回放和联机。 |
| [statedump](statedump.md) | 把游戏状态写成 YAML，并比较两次运行。 |
| [softraster](softraster.md) | 在 CPU 上绘制游戏，用于测试和工具。 |
| [gamedebug](gamedebug.md) | 在运行中的游戏上显示碰撞体、图表、控制台和变量。 |
| [mcp](mcp.md) | 让编程智能体检查、步进和驱动运行中的游戏。 |
| [智能体技能](agent-skill.md) | 让编程智能体学会这个引擎的命令、格式和工具。 |
