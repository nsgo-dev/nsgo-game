<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/zh-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/zh-light.webp">
    <img src="../../.github/banner/zh-light.webp" alt="NSGo Game：用 Go 编写游戏，一套代码发布到六个构建目标" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <strong>简体中文</strong> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <a href="README.es.md">Español</a> |
  <a href="README.fr.md">Français</a> |
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="版本" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go 参考文档" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="许可证" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  面向 <a href="https://nsgo.dev">NSGo</a> 的纯 Go 2D/3D 游戏引擎与实时 3D 工具包 — 一套代码覆盖 macOS、iOS、Windows、Linux、Android 与 Web。
</p>

**NSGo Game**（`github.com/nsgo-dev/nsgo-game`）让你在单个 NSGo 视图中绘制游戏画面，同时将 HUD、菜单和对话框保留为原生 NSGo 视图。每个包均可独立导入，仅使用 NSGo 公开 API，无手写 C 代码。

[官网](https://nsgo.games) · [文档](https://nsgo.games/zh/docs/) · [演练场](https://nsgo.games/playground/) · [作品展示](https://nsgo.games/showcase/) · [API 参考](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## 特性

- **纯 Go，六个构建目标**：无需 `cgo`，一套代码构建到 macOS、iOS、Windows、Linux、Android 与 Web（[平台支持](../../docs/public/zh/platforms.md)）。
- **统一的 2D 与 3D 基础**：共享固定步长循环、输入系统、混音器、资源管线与场景管理，可在同一游戏中自由混用 2D 与 3D。
- **不止于游戏的 3D**：用纯文本编写 glTF、PBR 与 CSG 场景并按时间轴播放，支持 GPU 或无头渲染（[scenemodel](../../docs/public/zh/scenemodel.md)、[render3d](../../docs/public/zh/render3d.md)、[cutscene](../../docs/public/zh/cutscene.md)）。
- **可视化场景编辑器与启动器**：运行 `go tool game editor` 或安装独立桌面应用，实时编辑 2D/3D 场景（[编辑器](../../docs/public/zh/editor.md)、[启动器](../../docs/public/zh/launcher.md)）。
- **全纯文本 YAML**：场景、预制体、材质、动画、数据表与项目配置均采用带版本与 Schema 校验的 YAML（[文件格式](../../docs/public/zh/formats.md)）。
- **为 AI 编程智能体而建**：内置 `llms.txt`、JSON Schema、[`mcp`](../../docs/public/zh/mcp.md) 运行时检查、[`statedump`](../../docs/public/zh/statedump.md) 状态差异与 [智能体技能](../../docs/public/zh/agent-skill.md)。

## 快速开始

需要 **Go 1.27.5+** 与 **NSGo `v0.7.0+`**（构建 iOS 需要 macOS 与 Xcode）。

```sh
# 1. 创建新项目（使用 -template <name> 从 27 个模板中选择）
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. 原生热重载运行
cd mygame
go tool nsgo dev

# 3. 在浏览器中运行（WebAssembly）
go tool nsgo dev -target web
```

也可从 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest) 下载独立桌面版 **NSGo Game Editor**、通过 Go 直接启动，或安装智能体技能：

```sh
# 安装独立版 NSGo Game Editor（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# 或直接通过 Go 启动场景编辑器
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# 安装智能体技能
bunx skills add nsgo-dev/nsgo-game
```

阅读[快速开始](../../docs/public/zh/getting-started.md)或 9 章[教程：Star Catcher](../../docs/public/zh/tutorial.md)，从零构建并发布完整游戏。

## 包概览

按需从 `github.com/nsgo-dev/nsgo-game/pkg/<name>` 导入。可在 [nsgo.games/packages](https://nsgo.games/packages/) 浏览完整目录，或查阅 [API 稳定性](../../docs/public/zh/stability.md)。

| 领域 | 核心包 |
| --- | --- |
| **核心 2D** | `gameloop`（[主循环](../../docs/public/zh/loop.md)）、`sprite`、`tilemap`、`tilemap/tileshape`、`scene`、`sceneformat`、`screen`、`input`、`sound`、`text`、`assets`、`resource`、`save`、`math2d`、`random`、`mempool`、`spatial`、`loaderr`（[错误](../../docs/public/zh/errors.md)）、`lfs`（[Git LFS](../../docs/public/zh/assets.md)）、`expr`（[表达式](../../docs/public/zh/expr.md)） |
| **物理与 AI** | `physics`（[2D 刚体](../../docs/public/zh/physics2d-rigid.md)）、`physics3d`、`ai`、`ai/cover3d`、`ai/perception3d`、`ai/smart3d`、`ai/tactical3d`、`pathfind`、`pathfind/navbake`、`pathfind3d`、`pathfind3d/navbake3d`、`vehicle3d` |
| **3D 与渲染** | `math3d`、`mesh3d`、`scene3d`、`render3d`、`fluid3d`、`gltf`、`ktx2`、`scenemodel`、`proctex`、`anim3d`、`world3d`、`voxel`（[Blender](../../docs/public/zh/3d-models-blender.md)） |
| **动画与特效** | `tween`、`motion`、`animclip`、`skeletal`、`particles`、`pixelfx`、`lights2d`、`postfx`、`cutscene`、`camera`、`quality`、`sessionstats` |
| **玩法套件** | `flow`、`dialogue`、`entities`、`platformer`、`rooms`、`worldmap`、`fog`、`procgen`、`stats`、`tags`、`inventory`、`ability`、`cues`、`quest`、`loot`、`rpgdata`、`battle`、`spawn`、`cards`、`bullets`、`fighting`、`framedata`、`rts`、`rhythm`、`idle`、`vn`、`undo`、`cards/deck`、`farming`、`gametime`、`hostbridge`、`match3`、`mergegame`、`placement`、`progression` |
| **UI 与本地化** | `gameui`、`l10n`、`a11y` |
| **联机与在线** | `online/netplay`、`online/voice`、`online/gameserver`、`online/accounts`、`online/cloudsave`、`online/leaderboard`、`online/leaderboard/selfhost`、`online/achievements`、`online/presence`、`online/steam`、`online/steamworks`、`online/eos`、`online/liveops`、`online/storeverify`、`online/admin`、`online/audit`、`online/servicehealth`、`online/backend`、`online/wsclient`、`online/httpfetch`、`online/economy`、`online/records`、`online/social`、`online/realtime`、`online/lan`、`online/portmap`、`online/antiaddiction`、`modding`、`gameplugin` |
| **编辑器与工具** | `editor`、`launcher`（[启动器](../../docs/public/zh/launcher.md)）、`project`、`tooling/refs`、`tooling/gamedebug`、`mcp`、`replay`、`statedump`、`tooling/playtest`、`gametest`、`softraster`、`placeholder`、`datatable`、`jsonschema`、`importsettings`、`tooling/library` |

## 模板与示例

运行 `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` 查看 27 个开箱即用的游戏模板（横版平台、RPG、Roguelike、塔防、RTS、幸存者、回滚格斗、联机合作、3D 动作、FPS、赛车、卡牌、音游、视觉小说等），详见[模板说明](../../docs/public/zh/templates.md)。

使用 `go tool nsgo dev ./examples/<name>` 在本地运行示例，或在[演练场](https://nsgo.games/playground/)中直接体验：

| 示例 | 亮点 | 源码 |
| --- | --- | --- |
| **Cave Run** | 搭配原生 HUD 与菜单的 2D 平台游戏 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 覆盖全部六个目标的俯视角地牢冒险 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 结合粒子与物理的双摇杆射击游戏 | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | glTF 与 PBR 光照的 2D ↔ 3D 场景切换 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | 蒙皮角色、物理天空、阴影与 GPU 粒子 | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | 自带场景编辑器与插件的小型游戏 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | 无 NSGo 应用的无头固定步长服务端（`go build`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 文档

| 主题 | 简体中文 | English |
| --- | --- | --- |
| 概览与快速开始 | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) |
| 教程与模板 | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) |
| 编辑器、格式与 3D | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) |
| AI 智能体与 MCP | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) |
| 引擎迁移指南 | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) |
| 稳定性与发布 | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) |

## 构建目标与兼容性

| `game` | Go | NSGo | 构建目标 |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS、iOS、Windows、Linux、Android、Web（[支持矩阵](../../docs/public/zh/platforms.md)） |

主机平台（Nintendo Switch、PlayStation、Xbox）因 SDK 受 NDA 限制且依赖 C 工具链而不在支持范围内。实验性目标见[平台支持](../../docs/public/zh/platforms.md)，签名与商店打包见[构建与发布](../../docs/public/zh/shipping.md)。

## 开发

修改代码前请先阅读 [ARCHITECTURE.md](../../ARCHITECTURE.md)、[AGENTS.md](../../AGENTS.md) 与 [CONTRIBUTING.md](../../.github/CONTRIBUTING.md)。在仓库根目录运行检查与测试：

```sh
go tool nsgo check
go tool nsgo test ./...
```

缺陷、提案与计划工作统一在 [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues) 跟踪，版本历史见 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases)。

## 赞助

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## 许可证

采用 [Apache-2.0 许可证](../../LICENSE)。提交的贡献同样适用该许可证。
