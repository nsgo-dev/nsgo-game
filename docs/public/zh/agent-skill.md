---
title: 智能体技能
description: 让编程智能体学会这个引擎的命令、格式和工具。
group: 工具与工作流
order: 126
---

本仓库在 [`skills/nsgo-game`](../../../skills/nsgo-game/SKILL.md) 发布了一个智能体技能（Agent Skill），让编程智能体了解如何通过 `go tool game` 命令行工具、纯文本 YAML 格式和 `game/mcp` 工具集来创建、构建、测试、检查并驱动 NSGo 游戏。

## 安装

Claude Code 和 Codex 可以从本仓库的插件一步安装该技能、一个引导技能（[`skills/nsgo-game-onboarding`](../../../skills/nsgo-game-onboarding/SKILL.md)）以及两个本地 MCP 服务器：`nsgo-game-editor` 运行 `go tool game mcp`（编辑器），`nsgo-game` 运行 `go tool nsgo mcp`（运行中的游戏），二者都在项目目录中启动。在 Claude Code 中：

```text
/plugin marketplace add nsgo-dev/nsgo-game
/plugin install nsgo-game@nsgo-dev
```

在 Codex 中，把 `nsgo-dev/nsgo-game` 仓库添加为插件市场（`.agents/plugins/marketplace.json`），再从中安装 `nsgo-game`。插件清单为 [`.claude-plugin/plugin.json`](../../../.claude-plugin/plugin.json) 与 [`.codex-plugin/plugin.json`](../../../.codex-plugin/plugin.json)。

引导技能会保留无关的 MCP 服务器，只安装缺少的部分，并通过只读的 `selection_get` 调用证明编辑器已连接，而不是因为配置文件存在就报告成功。对没有安装插件的智能体，`go tool game mcp prompt -host claude|codex|other` 会输出包含相同步骤的设置提示，可直接粘贴给它（[`game mcp`](cli.md#mcp)）；Connect 对话框的「Copy setup prompt」按钮则直接复制不区分宿主的提示。

### 手动安装

使用 `bunx skills add` 安装该技能：

```sh
bunx skills add nsgo-dev/nsgo-game
```

建议同时安装 NSGo 自身的 `nsgo` 技能，以涵盖核心 UI 组件、signal、`nsgotest` 与 `go tool nsgo`：

```sh
bunx skills add nsgo-dev/nsgo
```

如需让智能体实时检查并驱动运行中的游戏，请注册项目的两个 MCP 服务器：

```sh
go tool game mcp install
```

## 技能内容

- **[`SKILL.md`](../../../skills/nsgo-game/SKILL.md)**：项目核心规则（纯 Go、带版本号的纯文本 YAML 格式、`go tool nsgo check`/`test`、稳定性分级）、场景优先架构最佳实践、快速上手的 CLI 流程、最小 `gameloop.Loop` + `mcp.Attach` 接入示例，以及确定性 MCP 验证循环。
- **[`references/architecture-and-best-practices.md`](../../../skills/nsgo-game/references/architecture-and-best-practices.md)**：场景优先 2D/3D 架构指南（优先使用 `sceneformat` + `scenemodel`，避免用裸 `render3d`/`gpu` 手拼静态世界）、静态场景与动态实体混合模式、包分层选型表、`game.yaml`/`nsgo.yaml` 单一事实源契约与常见智能体反模式。
- **[`references/packages.md`](../../../skills/nsgo-game/references/packages.md)**：`github.com/nsgo-dev/nsgo-game` 下所有包的分组目录、导入路径与稳定性状态，与[API 稳定性](stability.md)保持一致。
- **[`references/cli-and-formats.md`](../../../skills/nsgo-game/references/cli-and-formats.md)**：全部 `go tool game` 子命令（[命令参考](cli-reference.md)）、配套模块工具、YAML 格式契约（[文件格式](formats.md)）、JSON Schema（[YAML 文件的 Schema](schemas.md)）及直接读取的外部工具格式（Tiled、LDtk、Aseprite、TexturePacker、BMFont、glTF、Yarn）。
- **[`references/mcp-tools.md`](../../../skills/nsgo-game/references/mcp-tools.md)**：`mcp.Bridge` 接入方法（[mcp](mcp.md)）与完整工具目录，覆盖场景/实体检查、固定步长循环控制、游戏坐标输入、实时生成与组件编辑、带诊断叠加层的截图、调试控制台可调参数、输入录制与回放、性能读数以及资源热重载。

## 典型智能体工作流

1. 使用 `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new` 创建项目，并用 `go tool game generate`、`go tool game assets` 与 `go tool game check` 搭建组件并校验资源和引用。
2. 构建或发布前运行 `go tool game doctor -json`，修复所有 error 发现。JSON 发现对象适合智能体或编辑器解析。
3. 在游戏的 `*core.Scope` 上挂载 `mcp.Bridge`，并运行 `go tool nsgo dev -automation`（或在测试中使用 `nsgotest.Start`）。
4. 通过 MCP 执行可复现验证：调用 `game_loop_pause` 暂停、`game_loop_seed` 设定随机种子、注入输入或生成实体、调用 `game_loop_step` 同步推进步数、通过 `game_entities_list` / `game_entity_inspect` / `game_component_get` 检查实体状态，并用 `game_screenshot` 截取叠加层画面。

## 新项目中的智能体文件

每个 starter 模板都包含写明项目规则与命令的 `AGENTS.md`，以及供 Claude Code 导入它的 `CLAUDE.md`。创建项目后运行 `go tool game mcp install` 配置编辑器和游戏 MCP 连接，然后在修改代码前运行对应的 `go tool nsgo check` 与 `go tool nsgo test`。
