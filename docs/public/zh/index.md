---
title: 概览
description: 面向 NSGo 应用的纯 Go 2D/3D 游戏引擎，以及这套指南的阅读路径。
group: 快速开始
order: 1
---

NSGo Game 是面向 [NSGo](https://nsgo.dev/zh/) 应用的纯 Go 2D/3D 游戏引擎。游戏绘制在一个视图中，菜单和对话框仍是叠在上面的原生 NSGo 视图。一套代码可构建到 macOS、iOS、Windows、Linux、Android 和 Web。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame
cd mygame
go tool nsgo dev
```

你需要 Go 1.27 或更高版本。新项目会自带它所需的 NSGo 版本。

## 你能做什么

- **2D 游戏**：精灵、瓦片地图、物理、光照、粒子，以及多种类型的玩法规则。
- **3D 游戏**：glTF 模型、基于物理的光照、动画、物理、地形和体素。
- **不做游戏也能用的 3D**：用文本编写场景，在时间轴上播放，有无窗口都能绘制。

循环、输入、声音、资源和场景是共用的，同一款游戏可以混用 2D 与 3D。场景、设置和游戏数据都是纯 YAML 文件，你、[编辑器](editor.md)和编程智能体都能修改。

## 从哪里开始

按以下顺序阅读，每一步只需要前面的内容。

1. **[快速开始](getting-started.md)**：创建并运行项目，加入精灵、输入和声音。
2. **[教程](tutorial.md)**：用九个短章做出一款完整的游戏。想从更接近自己想法的起点开始，可以按[游戏类型](genres.md)挑选一个[模板](templates.md)。
3. **核心概念**：[循环与场景](game-loop.md)、[输入与音频](input-and-audio.md)、[资源与项目文件](assets-and-project.md)，然后是[存档、数据、多语言和无障碍](save-and-data.md)。
4. **你要做的游戏**：[2D 绘制](sprites-and-tilemaps.md)以及[移动与 AI](physics-and-ai.md)，或者 [3D 场景](3d-scenes.md)以及 [3D 动画与物理](3d-animation-and-physics.md)。然后是[界面与玩法](ui-and-gameplay.md)。
5. **[编辑器](editor.md)**、**[命令行](cli.md)**、**[测试](testing-and-ai.md)**。
6. **[联机与在线服务](multiplayer-and-online.md)**、**[模组](modding.md)**：游戏需要时再看。
7. **[构建与发布](platforms-and-shipping.md)**：目标平台、下载体积、签名和商店。

这些页面都先给出最短的可用做法，末尾再列出该主题的完整指南。

## 从其他引擎迁移

这些指南逐一说明你熟悉的概念对应什么：[Godot](from-godot.md)、[Unity](from-unity.md)、[Unreal Engine](from-unreal.md)、[Ebitengine](from-ebitengine.md)、[GameMaker](from-gamemaker.md)、[Construct](from-construct.md) 和 [RPG Maker](from-rpgmaker.md)。

## 查阅资料

- [包目录](package-catalog.md)：每个包的导入路径和指南。
- [文件格式](formats.md)及其 [Schema](schemas.md)：游戏读写的每一种文件。
- [API 稳定性](stability.md)：各版本之间可能变化的内容。
- [排障](troubleshooting.md)：新手最常遇到的错误。

要在已有的 NSGo 应用中使用本引擎，运行 `go get github.com/nsgo-dev/nsgo-game`，只导入需要的包；其余部分不会被链接。
