<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game：用 Go 编写游戏，一套代码发布到六个构建目标" width="100%">
</h1>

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
  <strong>面向 <a href="https://nsgo.dev">NSGo</a> 的纯 Go 2D 与 3D 游戏引擎和实时 3D 工具包：一套代码覆盖 macOS、iOS、Windows、Linux、Android 和 Web。</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">官网</a> ·
  <a href="https://nsgo.games/docs/">英文文档</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">作品展示</a> ·
  <a href="https://nsgo.games/docs/api/">API 参考</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game**（`github.com/nsgo-dev/game`）为 [NSGo](https://github.com/nsgo-dev/nsgo) 应用补齐了构建和发布完整 2D、3D 游戏所需的一切，全部用纯 Go 编写，没有一行手写 C。

游戏画面绘制在一个 NSGo 视图里（`Canvas`、像素缓冲区、着色器或 GPU 视图），HUD、暂停界面、对话框和设置页则仍是普通的原生 NSGo 视图，保留原生的字体排版、输入法和无障碍支持。每个包都可以单独导入，并且只使用 NSGo 的公开 API，应用没有导入的包不会链接进来。

## 特性

- **纯 Go，六个构建目标**：一套 Go 代码发布到 **macOS、iOS、Windows、Linux、Android 和 Web**，不含手写 C，也不用 `cgo`（[平台支持](../../docs/zh/platforms.md)）。
- **绘制的游戏画面，原生的界面**：在单个视图中以 60 fps 或屏幕刷新率渲染游戏世界，分数、菜单和对话框仍是原生 NSGo 视图。
- **2D 与 3D 共用同一套基础**：固定步长的 `gameloop.Loop`、输入动作、混音器、资源、存档和场景切换在 2D 与 3D 之间共用，同一个游戏里可以自由混用两者。
- **不只用于游戏的 3D**：用基本体、glTF 模型和 CSG 实体在文本文件里描述 3D 场景，在可跳转的过场时间轴上播放，再用 GPU 或无窗口的 headless 方式渲染；[Kiln](https://github.com/nsgo-dev/kiln-app) 这类工具用的也是同一套包（[scenemodel](../../docs/zh/scenemodel.md)、[render3d](../../docs/zh/render3d.md)、[cutscene](../../docs/zh/cutscene.md)）。
- **可视化 2D 与 3D 场景编辑器**：运行 `go tool game editor`，即可使用实时视口、场景层级、检查器、变换操纵器、资源浏览器和 Go 插件 API（[编辑器指南](../../docs/zh/editor.md)）。
- **一切皆纯文本 YAML**：场景、预制体、材质、动画、数据表、弹幕模式、任务、输入映射和项目设置都是带版本号、经 schema 校验的 YAML，在 Git 里审阅清晰，人和 AI 智能体都容易编辑（[文件格式](../../docs/zh/formats.md)）。
- **为 AI 编程智能体而设计**：附带 `llms.txt` / `llms-full.txt`、JSON Schema、通过 [`game/mcp`](../../docs/zh/mcp.md) 进行的运行时场景检查、确定性的 [`statedump`](../../docs/zh/statedump.md) 差异对比，以及可安装的[智能体技能](../../docs/zh/agent-skill.md)。
- **141 个模块化包和 27 个入门模板**：从精灵、瓦片地图、刚体物理到 glTF PBR 渲染、专用服务器和自托管排行榜，每个包都有文档，并标注为 `stable` 或 `experimental`（[API 稳定性](../../docs/zh/stability.md)）。

## 快速开始

需要 **Go 1.27+** 和 **NSGo `v0.4.0+`**（构建 iOS 需要 macOS 和 Xcode）。

```sh
# 1. 创建新游戏项目（加上 -template <name> 可从 27 个模板中选择）
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. 以原生方式运行，保存时热重载
cd mygame
go tool nsgo dev

# 3. 在浏览器中运行（WebAssembly）
go tool nsgo dev -target web
```

也可以从 [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) 下载独立的桌面版 **NSGo Game Editor**（macOS `.dmg`、Windows `-setup.exe`、Linux `.AppImage`/`.deb`/`.pkg.tar.gz`；创建项目、运行游戏和构建导出需要从 [go.dev/dl](https://go.dev/dl/) 安装 **Go 1.27+**），或者通过 Go 启动它，或者安装面向编程智能体的技能：

```sh
# 安装独立的 NSGo Game Editor（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# 或者直接通过 Go 运行场景编辑器
go run github.com/nsgo-dev/game/cmd/game@latest editor

# 为编程智能体安装 Agent Skill
bunx skills add nsgo-dev/game
```

完整流程见[快速开始](../../docs/zh/getting-started.md)，也可以跟随共 9 章的[教程：Star Catcher](../../docs/zh/tutorial.md)，从空项目一路做到发布游戏。

## 包概览

从 `github.com/nsgo-dev/game` 中只导入你需要的部分。在 [nsgo.games/packages](https://nsgo.games/packages/) 浏览全部 141 个包的交互式目录，或者查看 [API 稳定性](../../docs/zh/stability.md)。

| 领域 | 主要包 |
| --- | --- |
| **2D 核心** | `game`（[循环](../../docs/zh/loop.md)）、`sprite`、`tilemap`、`tilemap/tileshape`、`scene`、`sceneformat`、`screen`、`input`、`sound`、`text`、`assets`、`resource`、`save`、`math2d`、`random`、`mempool`、`spatial`、`loaderr`（[错误](../../docs/zh/errors.md)） |
| **物理与导航** | `physics`（[2D 刚体](../../docs/zh/physics2d-rigid.md)）、`physics3d`、`ai`、`ai/cover3d`、`ai/perception3d`、`pathfind`、`pathfind/navbake`、`pathfind3d`、`pathfind3d/navbake3d`、`vehicle3d` |
| **3D 与渲染** | `math3d`、`scene3d`、`render3d`、`gltf`、`ktx2`、`scenemodel`、`anim3d`、`world3d`、`voxel`（[Blender 指南](../../docs/zh/3d-models-blender.md)） |
| **动画与视觉特效** | `tween`、`motion`、`animclip`、`skeletal`、`particles`、`pixelfx`、`lights2d`、`postfx`、`cutscene`、`quality`、`sessionstats` |
| **玩法与类型套件** | `flow`、`dialogue`、`entities`、`platformer`、`rooms`、`worldmap`、`fog`、`procgen`、`stats`、`tags`、`inventory`、`ability`、`cues`、`quest`、`loot`、`rpgdata`、`battle`、`spawn`、`cards`、`bullets`、`fighting`、`framedata`、`rts`、`rhythm`、`idle`、`vn`、`undo`、`cards/deck`、`farming`、`gametime`、`hostbridge`、`match3`、`mergegame`、`placement`、`progression` |
| **界面、本地化与无障碍** | `gameui`、`l10n`、`a11y` |
| **多人与在线** | `online/netplay`、`online/gameserver`、`online/accounts`、`online/cloudsave`、`online/leaderboard`、`online/leaderboard/selfhost`、`online/achievements`、`online/presence`、`online/steam`、`online/steamworks`、`online/eos`、`online/liveops`、`online/admin`, `online/audit`、`online/servicehealth`、`online/backend`、`online/wsclient`、`online/economy`、`online/records`、`online/social`、`online/realtime`、`online/lan`、`online/portmap`、`online/antiaddiction`、`modding`、`gameplugin` |
| **编辑器、工具与测试** | `editor`、`project`、`tooling/refs`、`tooling/gamedebug`、`mcp`、`replay`、`statedump`、`tooling/playtest`、`gametest`、`softraster`、`placeholder`、`datatable`、`jsonschema`、`importsettings`、`tooling/library` |

## 入门模板

用 `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame`（或 `nsgo init -template github.com/nsgo-dev/game/template/<name>`）可以从 27 个模板中任选一个，生成可运行、带测试的游戏。运行 `go run github.com/nsgo-dev/game/cmd/game@latest new -list` 或阅读[模板](../../docs/zh/templates.md)了解详情。

| 2D 模板 | 说明 | 3D 与特色模板 | 说明 |
| --- | --- | --- | --- |
| `starter` | 最简单的点击得分 2D 入门项目（默认） | `action3d` | 第三人称 3D 动作冒险，带环绕相机和动画混合 |
| `platformer2d` | 横版平台跳跃，带土狼时间、跳跃缓冲和房间 | `fps3d` | 第一人称 3D 射击竞技场，带即时命中/抛射物武器和 AI 波次 |
| `rpg2d` | 俯视角 RPG，带分支对话、背包、任务和存档 | `racing3d` | 3D 射线检测车辆赛道竞速，带对手、检查点和最佳圈速幽灵 |
| `roguelike2d` | 基于种子的 5 层回合制 Roguelike，带 BSP 洞穴和掉落表 | `fighting2d` | 1v1 2D 格斗，带搓招输入、连段、帧数据和电脑对手 |
| `towerdefense2d` | 可升级的防御塔、YAML 敌人波次、经济系统和生命值 | `cards2d` | 拖放式单人卡牌游戏，带 YAML 牌组和发牌 |
| `rts2d` | 即时战略遭遇战，带战争迷雾、流场寻路和编队 | `puzzle2d` | 网格滑块解谜，带 YAML 关卡、撤销/重做和星级评分 |
| `shmup2d` | 纵版射击，带 YAML 弹幕模式、波次和三阶段 Boss | `rhythm` | 4 轨节奏游戏，带谱面、音频时钟和延迟校准 |
| `idle` | 生产器、升级、大数值、离线收益和转生 | `visualnovel` | 基于 Yarn Spinner 的分支视觉小说，带回看、存档和 EN/中文 |
| `coop2d` | 权威端合作房间规则：房间码、邀请链接、重新加入、复活和重生（尚无传输层） | | |
| `versus2d` | 带回滚网络同步的在线一对一对决，经由游戏自带中继的房间码和邀请链接、再战和本地对战 | | |

## 可玩示例

在 [Playground](https://nsgo.games/playground/) 中直接在浏览器里试玩示例，或者用 `go tool nsgo dev ./examples/<name>` 在本地运行。

| 示例 | 类型 / 重点 | 源码 |
| --- | --- | --- |
| **Cave Run** | 横版 2D 平台跳跃，带原生 HUD 和菜单 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 俯视角瓦片地牢冒险，支持全部六个目标 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 双摇杆竞技场射击，涵盖粒子、物理和输入 | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | 粒子压力测试，保持 5,000 个活跃粒子 | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | 触屏优先的 6×6 滑动三消，不依赖任何外部资源 | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | 2D ↔ 3D 场景切换，带 glTF 立体场景、PBR 光照和共用的输入/音频 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | 自带场景编辑器和编辑器插件的小游戏 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | 完整的 9 章分步教程游戏 | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | 双角色视觉小说场景，带选项、回看、自动和跳过 | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | 在普通 Go 进程中运行的固定步长对局，不需要 NSGo 应用或 cgo（用 `go build`，而不是 `nsgo dev`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 文档

| 主题 | 文档 |
| --- | --- |
| 概览与架构 | [概览](../../docs/zh/index.md) |
| 安装与第一个游戏 | [快速开始](../../docs/zh/getting-started.md) |
| 9 章完整教程 | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| 可视化场景编辑器 | [场景编辑器](../../docs/zh/editor.md) |
| 纯文本 YAML 格式与 Schema | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| 入门模板与命令行 | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D 与 Blender 流程 | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI 智能体与 MCP | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| 从其他引擎迁移 | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API 稳定性、平台与发布 | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## 仓库结构

```text
game/
├─ go.mod / go.work     Go 模块 github.com/nsgo-dev/game（根目录无 Go 文件，库包位于 pkg/）
├─ cmd/                 交付给用户的可执行程序（game、nsgo-game、editor 以及各服务守护进程）
├─ internal/            跨子目录共用的辅助代码、CLI 实现、仅供本仓库使用的库、全仓库检查和 sizeprobe CI 夹具
├─ pkg/                 库包（github.com/nsgo-dev/game/pkg/<name>）
│  ├─ online/           在线服务与 netplay
│  ├─ tooling/          发布构建不会链接的构建与开发期工具
│  └─ editor/           场景编辑器（theme/、keychain/、editorcmd/、editormcp/、internal/<feature>/）
├─ template/            27 个 Go 模块形式的入门模板，供 game new / nsgo init 使用
├─ examples/            可玩示例游戏、专用服务器与视觉小说示例，以及 9 章教程
├─ library/             共享的资源、插件与模板库索引
├─ skills/              Agent Skills 包（bunx skills add nsgo-dev/game）
├─ docs/                双语站点文档（en/ 和 zh/）
├─ docs/design/editor/       pkg/editor 所实现的编辑器设计画板
├─ apps/website/             官网 https://nsgo.games（TanStack Start + React）
├─ tools/benchmarks/          基准测试基线和包体积预算
├─ tools/               贡献者工具模块（changelog、agenteval、gameschema、gameapi、pixelfxref）
└─ .github/changelog.d/         发布变更日志片段
```

## 目标平台与兼容性

| `game` | Go | NSGo | 构建目标 |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS、iOS、Windows、Linux、Android、Web（[功能矩阵](../../docs/zh/platforms.md)） |

各目标的功能支持和 CI 测试覆盖范围不同，逐项功能矩阵、实验性目标（HarmonyOS、tvOS、watchOS 和小程序）以及上游缺口链接见[平台支持](../../docs/zh/platforms.md)。游戏主机（Nintendo Switch、PlayStation 和 Xbox）不在支持范围内：它们的 SDK 受 NDA 约束且需要 C 工具链，而 NSGo 和本仓库是不含手写 C 的纯 Go 项目。签名、公证、应用商店打包和跨目标 `nsgo check` 见[构建与发布](../../docs/zh/shipping.md)。

## 贡献与许可证

欢迎贡献。本地测试命令、跨目标检查、编码规范和 Pull Request 指南见 [CONTRIBUTING.md](../CONTRIBUTING.md)。

基于 [Apache-2.0 许可证](../../LICENSE)发布。
