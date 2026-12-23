---
title: YAML 文件的 Schema
description: 用公开的 JSON Schema 在编辑器中补全、说明和检查 YAML 文件。
group: 参考
order: 203
---

游戏作者编写的每个文件都是 YAML 文本，每种格式都有一份 JSON Schema，编辑器和 AI 工具可借此在编写文件时补全键名、悬停显示字段说明并标出错误，而不必等到游戏加载时才发现。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
```

## 已发布的 Schema

| 格式 | Schema | 文件 |
| --- | --- | --- |
| 场景，版本 1 | `https://nsgo.games/schemas/scene.v1.json` | `*.scene.yaml`，由 `sceneformat.Parse` 读取 |
| 场景，版本 2 | `https://nsgo.games/schemas/scene.v2.json` | 实例化或继承其他场景文件、引用 glTF 模型、放置粒子发射器，或含分层瓦片地图或 LDtk 关卡的 `*.scene.yaml`，由 `sceneformat.Parse` 读取 |
| 场景，版本 3 | `https://nsgo.games/schemas/scene.v3.json` | 使用视差或重复图层或瓦片地图偏移（及全部版本 2 特性）的 `*.scene.yaml`，由 `sceneformat.Parse` 读取 |
| 场景，版本 4 | `https://nsgo.games/schemas/scene.v4.json` | 包含 3D 光源、场景环境（天空、环境光/IBL、雾效、色调映射、曝光）、3D 相机、反射探针或光照探针网格（及全部版本 3 特性）的 `*.scene.yaml`，由 `sceneformat.Parse` 读取 |
| 光照探针网格，版本 1 | `https://nsgo.games/schemas/lightprobes.v1.json` | 由编辑器烘焙、场景 `lightProbeGrid.data` 指定的 `*.probes.yaml`，由 `render3d.ParseLightProbeGrid` 和 `render3d.LoadLightProbeGridFS` 读取 |
| 声明式着色器节点图，版本 1 | `https://nsgo.games/schemas/shadergraph.v1.json` | 编译为可移植 WGSL 的 `*.shadergraph.yaml` PBR 与无光照材质图，由 `render3d.ParseShaderGraph` 和 `render3d.LoadShaderGraphFS` 读取 |
| 图块集，版本 1 | `https://nsgo.games/schemas/tileset.v1.json` | `*.tileset.yaml`，由 `tilemap.ParseTileset` 和 `tilemap.LoadTilesetFS` 读取 |
| 导入设置，版本 1 | `https://nsgo.games/schemas/import.v1.json` | 资源旁的 `*.import.yaml`，由 `importsettings.Parse` 和 `game assets` 读取，其中的署名由 `game release` 和 `game credits` 读取（见[命令行](cli.md#assets)） |
| 生成资源来源，版本 1 | `https://nsgo.games/schemas/source.v1.json` | 生成资源旁的 `*.source.yaml`，在编辑器中选定候选资源时写入并由 `credits` 与 `game release` 检查许可证，由 `importsettings.ParseAssetSource` 读取 |
| 体素世界，版本 1 | `https://nsgo.games/schemas/voxel.v1.json` | `*.voxel.yaml`，由 `voxel.Parse` 和 `voxel.LoadYAML` 读取 |
| 本地化字符串表，版本 1 | `https://nsgo.games/schemas/l10n.v1.json` | 每种语言一个 `*.yaml` 文件（如 `locales/en.yaml`），由 `l10n.ParseYAML` 和 `l10n.Catalog.LoadYAML` 读取 |
| 地形定义，版本 1 | `https://nsgo.games/schemas/terrain.v1.json` | `*.terrain.yaml`，由 `world3d.ParseTerrain` 和 `world3d.LoadTerrainFS` 读取 |
| 3D 网格地图，版本 1 | `https://nsgo.games/schemas/gridmap.v1.json` | `*.gridmap.yaml`，由 `world3d.ParseGridMap` 和 `world3d.LoadGridMapFS` 读取 |
| 3D 植被层，版本 1 | `https://nsgo.games/schemas/foliage.v1.json` | `*.foliage.yaml`，由 `world3d.ParseFoliage` 和 `world3d.LoadFoliageFS` 读取 |
| 导航网格，版本 1 | `https://nsgo.games/schemas/navmesh.v1.json` | `game navmesh` 烘焙、场景 `navMesh` 指定的 `*.navmesh.yaml`，由 `navbake3d.Parse` 和 `navbake3d.LoadFS` 读取（见 [navbake3d](navbake3d.md)） |
| 项目文件，版本 1 | `https://nsgo.games/schemas/game.v1.json` | `game.yaml`（版本 1，带 `editor.plugins`），由 `project.Parse` 读取并升级为版本 2 |
| 项目文件，版本 2 | `https://nsgo.games/schemas/game.v2.json` | 项目根目录的 `game.yaml`，由 `project.Parse` 读取 |
| 插件清单，版本 1 | `https://nsgo.games/schemas/plugin.v1.json` | Go 插件模块根目录的 `plugin.yaml`，由 `manifest.Parse` 和 `manifest.ParseFS` 读取（见[插件](plugins.md)） |
| 行为树，版本 1 | `https://nsgo.games/schemas/bt.v1.json` | `*.bt.yaml`，由 `ai.ParseBehaviorTree` 和 `ai.LoadBehaviorTreeFS` 读取 |
| AI 状态树，版本 1 | `https://nsgo.games/schemas/statetree.v1.json` | `*.statetree.yaml`，由 `ai.ParseStateTree` 和 `ai.LoadStateTreeFS` 读取 |
| 过场动画，版本 1 | `https://nsgo.games/schemas/cutscene.v1.json` | `*.cutscene.yaml` 视频过场动画，由 `cutscene.Parse` 读取 |
| 过场动画，版本 2 | `https://nsgo.games/schemas/cutscene.v2.json` | `*.cutscene.yaml` 视频或时间轴过场动画，由 `cutscene.Parse` 读取 |
| 试玩配置，版本 1 | `https://nsgo.games/schemas/playtest.v1.json` | `playtest.yaml`，由 `playtest.ParseConfig`、`go tool game playtest` 与 `game_playtest` 读取（见 [playtest](playtest.md)） |
| 触屏控件布局，版本 1 | `https://nsgo.games/schemas/touchlayout.v1.json` | `*.touch.yaml`，由 `input.ParseTouchLayout` 和 `input.TouchControls.Load` 读取（见 [input](input.md#屏幕触控控件)） |
| 震动序列，版本 1 | `https://nsgo.games/schemas/rumble.v1.json` | `*.rumble.yaml`，由 `input.ParseRumblePattern` 和 `input.LoadRumblePatternFS` 读取（见 [input](input.md#触觉反馈)） |
| 游戏界面屏幕，版本 1 | `https://nsgo.games/schemas/screen.v1.json` | `*.screen.yaml`，由 `gameui.ParseScreen` 和 `gameui.LoadScreenFS` 读取 |
| 游戏界面屏幕，版本 2 | `https://nsgo.games/schemas/screen.v2.json` | `*.screen.yaml`（版本 2，支持可复用片段 `screen:` 实例与按实例 `overrides:`），由 `gameui.ParseScreen`、`gameui.LoadScreenFS` 和 `gameui.ResolveScreen` 读取 |
| 游戏制作人员名单，版本 1 | `https://nsgo.games/schemas/credits.v1.json` | `credits.yaml`，由 `gameui.ParseCreditsFile` 读取 |
| 精灵状态机，版本 1 | `https://nsgo.games/schemas/states.v1.json` | `*.states.yaml`，由 `animclip.ParseStateMachine` 和 `animclip.FSStates` 读取 |
| 粒子发射器（2D），版本 1 | `https://nsgo.games/schemas/particles.v1.json` | `*.particles.yaml` / `*.emitter.yaml`，由 `particles.UnmarshalConfigYAML` 和 `particles.LoadConfigFS` 读取 |
| 粒子发射器（3D），版本 1 | `https://nsgo.games/schemas/particles3d.v1.json` | `*.particles3d.yaml`，由 `particles.UnmarshalConfig3DYAML` 和 `particles.LoadConfig3DFS` 读取 |
| 网络线路消息 Schema，版本 1 | `https://nsgo.games/schemas/wire.v1.json` | `*.wire.yaml`，由 `wire.Parse` 和 `game wire` 读取（见 [netplay/wire](netplay-wire.md)） |
| 网络房间状态 Schema，版本 1 | `https://nsgo.games/schemas/roomstate.v1.json` | `*.roomstate.yaml`，由 `roomstate.Parse` 和 `game roomstate` 读取（见 [netplay](netplay.md#房间状态roomstate)） |
| 网络实体世界复制配置，版本 1 | `https://nsgo.games/schemas/replication.v1.json` | `net/replication.yaml`，由 `netplay.ParseReplicationYAML` 读取（见 [netplay](netplay.md#实体世界复制worldsync)） |
| 模组清单，版本 1 | `https://nsgo.games/schemas/mod.v1.json` | 模组目录根部的 `mod.yaml`（版本 1），由 `modding.ParseManifest` 读取（见 [modding](modding.md)） |
| 模组清单，版本 2 | `https://nsgo.games/schemas/mod.v2.json` | `mod.yaml`（版本 2，支持可选依赖、冲突声明、平台过滤与内容叠加），由 `modding.ParseManifest` 读取（见 [modding](modding.md)） |
| 本地提醒，版本 1 | `https://nsgo.games/schemas/reminders.v1.json` | `reminders.yaml`，由 `liveops.ParseReminders` 和 `liveops.LoadRemindersFS` 读取（见 [liveops](liveops.md#本地提醒)） |
| Steam 创意工坊元数据，版本 1 | `https://nsgo.games/schemas/workshop.v1.json` | 模组 `mod.yaml` 旁的 `workshop.yaml`，由 `modding.ParseWorkshopMetadata` 读取（见 [modding](modding.md)） |
| 着色器材质，版本 1 | `https://nsgo.games/schemas/material.v1.json` | `*.material.yaml`，在 `game dev` 中热重载，由 `hotreload.ParseMaterial` 读取 |
| 资源文件，版本 1 | `https://nsgo.games/schemas/resource.v1.json` | 内置类型 `material`、`curve`、`gradient`、`animation`、`theme`、`busLayout`、`physicsMaterial`、`animgraph`、`sound`、`music` 和 `labelStyle` 的 `<名称>.<类型>.yaml`，由 `resource.Parse` 读取（见 [resource](resources.md)） |
| 骨骼绑定，版本 1 | `https://nsgo.games/schemas/skeletal.v1.json` | `*.skel.yaml`，由 `skeletal.Load` 读取（见 [skeletal](skeletal.md)） |
| 资源包清单，版本 1 | `https://nsgo.games/schemas/pack.v1.json` | 资源包或插件包根目录的 `pack.yaml`，由 `library.ParseManifest` 读取（见 [library](library.md)） |
| 包库索引，版本 1 | `https://nsgo.games/schemas/library.v1.json` | 包库根目录的 `index.yaml`，由 `library.ParseIndex` 读取（见 [library](library.md)） |
| 包库索引，版本 2 | `https://nsgo.games/schemas/library.v2.json` | 带 Go 插件 `plugins` 列表、包可带作者、主页、图标和截图，并带发布者和签名条目的 `index.yaml`，由 `library.ParseIndex` 读取（见 [library](library.md)） |
| 属性文件，版本 1 | `https://nsgo.games/schemas/stats.v1.json` | 带扁平 `immuneTo` 标签列表的游戏属性 YAML，由 `stats.Parse` 读取（见 [stats](stats.md)） |
| 属性文件，版本 2 | `https://nsgo.games/schemas/stats.v2.json` | 带 `tags`、`require`、`ongoing`、`stacking` 等玩法效果字段的属性 YAML，由 `stats.Parse` 读取（见 [stats](stats.md)） |
| 物品目录，版本 1 | `https://nsgo.games/schemas/inventory.v1.json` | 仅含物品的目录，由 `inventory.Parse` 读取（见 [inventory](inventory.md)） |
| 物品目录，版本 2 | `https://nsgo.games/schemas/inventory.v2.json` | 带 `renamed` 与 `retired` 段的目录，由 `inventory.Parse` 读取（见 [inventory](inventory.md)） |
| 任务书，版本 1 | `https://nsgo.games/schemas/quest.v1.json` | 仅含任务的任务书，由 `quest.Parse` 读取（见 [quest](quest.md)） |
| 任务书，版本 2 | `https://nsgo.games/schemas/quest.v2.json` | 带 `renamed` 与 `retired` 段的任务书，由 `quest.Parse` 读取（见 [quest](quest.md)） |
| 战利品表，版本 1 | `https://nsgo.games/schemas/loot.v1.json` | 战利品文档，由 `loot.Parse` 读取（见 [loot](loot.md)） |
| 节拍图，版本 1 | `https://nsgo.games/schemas/beatmap.v1.json` | 曲目旁的节拍图，由 `rhythm.ParseBeatMap` 读取（见 [rhythm](rhythm.md)） |
| 谱面，版本 1 | `https://nsgo.games/schemas/chart.v1.json` | 所引用节拍图旁的谱面，由 `rhythm.ParseChart` 读取（见 [rhythm](rhythm.md#谱面)） |
| 建造足迹，版本 1 | `https://nsgo.games/schemas/placement.v1.json` | 由 `placement.Parse` 读取的足迹文档（见 [placement](placement.md)） |
| 刷怪计划表，版本 1 | `https://nsgo.games/schemas/spawn.v1.json` | `*.spawn.yaml`，由 `spawn.Parse` 和 `spawn.LoadFS` 读取，并由 `game check` 检查（见 [spawn](spawn.md)） |
| 三消关卡，版本 1 | `https://nsgo.games/schemas/match3.v1.json` | `*.yaml` 关卡文件，由 `match3.ParseLevel` 和 `match3.LoadLevelFS` 读取（见 [match3](match3-levels.md)） |
| 卡牌定义集，版本 1 | `https://nsgo.games/schemas/cardset.v1.json` | 卡牌定义 `*.yaml` 文件，由 `deck.ParseCardSet` 读取（见 [cards](cards.md#牌堆)） |
| 游戏日历，版本 1 | `https://nsgo.games/schemas/calendar.v1.json` | `calendar.yaml`，由 `gametime.ParseCalendar` 和 `gametime.LoadCalendarFS` 读取（见 [gametime](gametime.md)） |
| 每日日程，版本 1 | `https://nsgo.games/schemas/schedules.v1.json` | `schedules.yaml`，由 `gametime.ParseSchedules` 和 `gametime.LoadSchedulesFS` 读取（见 [gametime](gametime.md)） |
| 昼夜光照，版本 1 | `https://nsgo.games/schemas/daynight.v1.json` | `daynight.yaml`，由 `gametime.ParseDayNight` 和 `gametime.LoadDayNightFS` 读取（见 [gametime](gametime.md)） |
| 作物，版本 1 | `https://nsgo.games/schemas/crops.v1.json` | `*.crops.yaml`，或开头注释指向该 schema 的 `crops.yaml`，由 `farming.ParseCrops` 和 `farming.LoadCropsFS` 读取，由 `game check` 检查（见 [farming](farming.md)） |
| 数据表外壳 | `https://nsgo.games/schemas/datatable.v1.json` | 所有 `*.yaml` 数据表，由 `datatable.LoadYAML` 读取；外壳校验 `version` 和 `rows`，`datatable.Schema[T]` 另可生成校验某行类型各列的 Schema |

Schema 的 URL 带有格式版本号。`scene.v4.json` 已在 `scene.v1.json`、`scene.v2.json` 与 `scene.v3.json` 旁发布，写着 `version: 1` 的文件仍按 `scene.v1.json` 校验（拒绝版本 2、3 和 4 新增的键），写着 `version: 2` 的文件仍按 `scene.v2.json` 校验（拒绝版本 3 和 4 新增的键），写着 `version: 3` 的文件仍按 `scene.v3.json` 校验（拒绝版本 4 新增的键）；`Encode` 写入的是文档自身版本的 Schema。

## 让编辑器使用 Schema

场景文件在第一行写明自己的 Schema，`sceneformat.Encode` 每次保存都会写入这一行：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Cave Room
```

YAML 语言服务器（`yaml-language-server`）会读取这条注释，VS Code 的 YAML 扩展（`redhat.vscode-yaml`）运行的就是它，配置了它的 Neovim、Helix 和 Zed 也一样，因此文件无需其他配置即可校验。`Parse` 会像对待其他注释一样忽略它。每个格式一旦发布了 Schema，其编码函数都会在文件开头写一行同样的注释，指向文档自身版本的 Schema：`importsettings.Encode` 写 `import.v1.json`，`modding.EncodeManifest` 写 `mod.v1.json` 或 `mod.v2.json`，`resource.Encode` 为内置类型写 `resource.v1.json`，`quest.Encode` 写 `quest.v1.json` 或 `quest.v2.json`，`inventory.Catalog.Encode` 写 `inventory.v1.json` 或 `inventory.v2.json`，`stats.Encode` 写 `stats.v1.json` 或 `stats.v2.json`，`library.EncodeIndex` 写 `library.v1.json` 或 `library.v2.json`。

没有这条注释的文件，可以在编辑器设置里把文件模式映射到 Schema，例如 VS Code 的 `.vscode/settings.json`：

```json
{
  "yaml.schemas": {
    "https://nsgo.games/schemas/scene.v1.json": "*.scene.yaml"
  }
}
```

## Schema 检查什么

场景 Schema 由 `sceneformat.Parse` 解码所用的 Go 类型生成，键名、类型和说明都与代码一致：

- `version` 必填，且必须为 `1`。
- 每个对象都拒绝未定义的键，与 `Parse` 一致，拼错的键会在写错的位置被标出。
- 每个属性的说明就是它的 Go 文档注释。
- 每个数值都限制在其 Go 类型能容纳的范围内，例如 `float32` 坐标不超过约 3.4e38，`int` 类型的 `order` 不超出 64 位，因此 `Parse` 会溢出的值会被标出。
- 类型本身表达不了的约束来自字段上的 `schema` 结构体标签：必填键（`version`、图层的 `name`、对象的 `id`、精灵的 `atlas` 和 `frame`、相机边界的 `width` 和 `height`）、`space` 的可选值，以及数值范围，例如 `alpha` 在 [0, 1] 内、`zoom` 为正数。

Schema 一次只看一个文件，因此跨越整个文档的规则仍由 `Parse` 检查：图层名和对象 ID 唯一、瓦片地图的 `ref` 指向 `tilemaps` 中的条目、瓦片地图只用一种模式、内联网格的尺寸，以及 `core.ParseColor` 能解析的颜色。个别地方 Schema 比 `Parse` 更严格，例如 `Parse` 会把 `null` 读作字段的零值，而 Schema 会拒绝它；`Encode` 写出的每个场景都能通过 Schema 校验，由模糊测试保证。

导入设置的 Schema 同样只逐个检查字段：已知的键、允许的 `filter`、`format` 和音频 `format` 取值，不为负的尺寸、采样率、间距和模型缩放，以及署名必填的 `author` 和 `license`。它不描述字段之间的组合规则，因为 Schema 生成器不输出 `not` 或依赖关键字，而循环的终点与起点的大小关系也无法用 JSON Schema 表达；因此没有任何部分或含有 `image`、`audio`、`font` 和 `model` 中多于一个部分的附属文件、同时设置 `peakDB` 和 `rmsDB`、字体的 `chars` 含有控制字符、循环终点不在起点之后、输出为 `aac` 或 `mp3` 却带循环、以及 `license` 不是 SPDX 许可证表达式的附属文件，仍由 `importsettings.Parse` 和 `game assets` 拒绝，而编辑器会把这样的文件显示为有效。

资源文件的 Schema 由每个内置类型一个分支的 `oneOf` 组成，其 `type` 选择校验其字段的分支；对于加载器会读取多种写法的格式，`jsonschema` 会输出并校验 `oneOf` 关键字，例如 `loot.Range` 既可写成一个整数，也可写成 `min`/`max` 映射。插件的资源类型字段无法被发布的 Schema 所知，因此没有分支覆盖它，`resource.Encode` 也不会为此类文件写入 Schema 注释行。

## 在 CI 中检查 Schema

`tools/gameschema` 把已发布的 Schema 写入 `docs/public/schemas`，网站在 `https://nsgo.games/schemas/` 提供这些文件。修改某种格式的 Go 类型或文档注释后，在仓库根目录重新生成：

```sh
go run ./tools/gameschema
```

CI 工作流会运行 `go run ./tools/gameschema -check`：提交的 Schema 与 Go 类型生成的结果不一致、缺少某个 Schema，或目录里有不再生成的 Schema 时都会失败。`tools/gameschema` 中的一个测试在 `tools` 模块里运行 `go tool nsgo test` 时做同样的检查。

`internal/repocheck` 中的 `TestEveryFormattestFormatHasASchemaOrAReason` 会在某个带一致性检查的格式既不在 `schemaDocs` 中、也不在 `programWrittenDocs` 许可清单中时失败，也会在某个手工编写的格式既不在 `schemaDocs` 中、也不在签入的 `authoredSchemaDebt` 列表中时失败：新增的人工编写格式必须在同一次改动中补上 Schema 与文档 URL，程序为自己写出的文件则要列明理由，而 `authoredSchemaDebt` 只会在其中已有格式补上 Schema 时缩短。

## 在 CI 中检查格式

Schema 检查的是有人编写的文件，格式自身的测试检查的是读写它的代码。每个读取 YAML 格式的包都在 `conformance_test.go` 中对规范形式（即编码器写出的字节）的 testdata 文件运行 `internal/formattest` 提供的共享检查：

```go
func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*quest.Book]{
		Decode: quest.Parse,
		Encode: quest.Encode,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "quest",
	})
}
```

对每个文件，这些检查要求：

- 加载后再保存，得到的字节与原文件相同；
- 再次保存同一个值、保存对该文件的第二次加载、保存对已保存输出的加载，得到的字节都相同，因此输出不依赖 map 顺序、时间或随机数；
- 加载时拒绝多出一个顶层键、缺少 `version`、`version: 0`，以及比格式能读取的最新版本还新一版的文件，且错误信息中写出该键名。

`Doc` 指明该格式在[文件格式](formats.md)页中的条目，即 `docs/public/en/formats.md` 和 `docs/public/zh/formats.md` 中条目标题前的 `<!-- format: quest -->` 一行；任一页缺少该条目，或条目中的 YAML 示例加载再保存后字节改变时，`Run` 都会失败，并打印格式为该示例保存出的内容。可选的 `#名称` 之前的路径必须是该包的路径，有两种格式的包为第二种命名，如 `achievements#progress`。`internal/repocheck` 中的 `TestFormatsPage` 检查该页的其余部分：两种语言列出相同的条目且顺序一致；不是任何 `Doc` 的条目都登记在它的 `codeFormats` 列表中，并写明读取该格式的声明，该包必须仍声明它，且条目中的 JSON 或 Yarn 示例能被这个读取函数加载；每个解码 JSON 的包都有条目，除非 `notJSONFormats` 写明了理由；每个名称以 `Version` 结尾的导出整数常量都在它的 `formatVersions` 列表中对应一个条目。`Doc` 可以是字符串字面量或字符串常量，以便该测试读取。

`internal/repocheck` 中的 `TestFormatPackagesRunConformance` 会在某个包用 `go.yaml.in/yaml/v3` 解码 YAML（无论是否宽松）、却没有任何测试调用 `formattest.Run` 时失败，因此跳过检查的新格式会让 CI 中的 `go tool nsgo test` 失败。解码 YAML 但不定义自己格式的包（例如 `loaderr`）列在该测试的 `notFormats` 中并写明理由。该测试以包为单位检查，调用一次即可满足，所以包含第二种格式的包必须自己为它也运行这些检查。其他测试依赖其注释或排版的手写 fixture 保持原样，它的规范形式另存为单独的文件（例如放在 `testdata/canonical/` 下）供这些检查使用。版本号放在其他键下的格式（例如 mod 清单的 `manifestVersion`）设置 `VersionField`，能读取多个版本的格式设置 `MaxVersion`。新增 testdata 文件时，先写好文档，再用 `FORMATTEST_UPDATE=1` 运行一次测试：它会在检查前用格式为每个文件保存出的内容重写该文件，编码器不会写出的注释会被丢弃。

## 项目场景 Schema

已发布的 `scene.v*.json` 只了解引擎固定的场景字段和 `navregion2d`，其余组件都保持自由格式。拥有自定义组件（及插件）的游戏可以生成项目专属的场景 Schema，校验每一个已注册的组件类型和字段：

```sh
go tool game schema -out schemas/scene.json
```

当项目有自己的编辑器命令时（`cmd/editor` 中导入 `pkg/editor/editorcmd` 的命令，或 `game generate editor` 写出的 `-tags gameeditor` 入口），`game schema` 会以 `-schema` 运行它，直接输出 `editorcmd.Options.Components`（附加内置物理和骨骼组件后）的场景 JSON Schema 并退出，不打开窗口。没有自己编辑器命令的项目会获得内置场景 Schema。输出是完全确定的（组件名升序排列、字段保持声明顺序、无时间戳），可以提交进版本控制或在 CI 中检查。

在 Go 中，`pkg/sceneformat` 直接提供相应的构建能力：

- `(*ComponentRegistry).Merge(other)` 将 `other` 中的所有组件类型以原子方式（全有或全无）合并到接收者中；若存在同名冲突，保持接收者不变，并在错误中列出冲突组件名与双方定义。
- `ComponentTypeSchema(t)` 为单个 `ComponentType` 构建 draft-07 JSON Schema，覆盖全部 `FieldKind`（`FieldBool`、`FieldInt`、`FieldFloat`、`FieldString`、`FieldStringList`、`FieldPointList`、`FieldPoint`、`FieldRect`、`FieldCircle`、`FieldPolygon`、`FieldBezierPoints`），并输出 `default`、`enum`、数值范围、说明和 `additionalProperties: false`。
- `(*ComponentRegistry).JSONSchema()` 按 `Names()` 升序生成场景对象 `components` 映射的 Schema，注册表非空时拒绝未注册的组件名。
- `SceneSchema(reg)` 构建完整的场景文档 Schema（接受 `MinVersion` 至 `CurrentVersion` 的版本），为 `ObjectDoc.components` 和 `ObjectOverride.components` 应用 `reg.JSONSchema()`（`reg` 为 nil 时为内置组件生成类型定义并保留 `additionalProperties: {}`）。

## 数据表的 Schema

数据表的行是游戏自己的 Go 类型，因此由 `datatable.Schema[T]` 为其构建 Schema，游戏把它写在数据表旁边：

```go
docs, err := sourcedocs.PackageDocs("internal/tables") // 来自 github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs
if err != nil {
	return err
}
s, err := datatable.Schema[tables.Enemy](jsonschema.Options{
	ID:    "https://example.com/schemas/enemies.json",
	Title: "Enemies",
	Docs:  docs,
})
if err != nil {
	return err
}
data, err := s.Marshal()
```

这份 Schema 描述 [YAML 数据表格式](datatable.md)：一个映射，必须有 `version` 且其值为 `1`，`rows` 是行列表，可以省略或写 `null` 表示空表；其他顶层键都会被标出。每行的键是 `LoadYAML` 匹配的列名：字段的 `table` 标签，其次是 `json` 标签，再次是 Go 字段名，拼写与 `MarshalYAML` 写出的一致；行的 Schema 位于 `#/definitions/<行类型>`。两个字段对应同一列的行类型会报错，与 `LoadYAML` 一致。`time.Duration` 单元格是 `"1.5s"` 这样的字符串或以纳秒计的整数，实现 `encoding.TextMarshaler` 或 `encoding.TextUnmarshaler` 的字段描述为字符串。字段在 `schema` 结构体标签中声明的约束通过 `jsonschema.ParseTag` 与数据表加载器共享，因此 Schema 与 `datatable` 执行同一套规则。Schema 会标出不对应任何字段的列和类型不符的单元格；`LoadYAML` 还会拒绝合并键（`<<`），而 YAML 语言服务器会在校验前先展开合并键，因此 Schema 无法标出它们。

`datatable.MarshalYAML` 会在数据表首行写入外壳 Schema `datatable.v1.json`：它校验 `version` 以及 `rows` 是映射列表，但不校验某张表的列。游戏如果生成了按行类型的 Schema，可以把它首行的 URL 换成自己的 Schema，从而逐列校验并补全。

## 在 Go 中构建和检查 Schema

- `jsonschema.Reflect(t, opts)` 从 Go 类型构建 draft-07 Schema：结构体字段成为属性，按 `yaml` 标签（或 `Options.FieldName`）命名；实现 `encoding.TextMarshaler` 或 `encoding.TextUnmarshaler` 的类型描述为字符串；具名结构体成为 `definitions`，通过 `$ref` 共享；整数和 `float32` 以其 Go 类型的取值范围为界；除非设置 `Options.AllowUnknown`，否则拒绝未知键。两个字段对应同一个键时报错，除非设置 `Options.FirstFieldWins` 保留第一个。字段的 `schema` 标签接受 `required`、`const=V`、`enum=A|B`、`minimum=N`、`maximum=N`、`exclusiveMinimum=N`、`exclusiveMaximum=N`、`minLength=N`、`minItems=N` 和 `maxItems=N`。
- `jsonschema.ParseTag(field)` 将字段的 `schema` 结构体标签解析为 `jsonschema.Tag`，供 `datatable` 等加载器执行与 `Reflect` 完全一致的约束。
- `sourcedocs.PackageDocs(dir)`（位于 `github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs`）把一个包的文档注释读入 `Options.Docs`，每个属性都以对应字段的注释作说明，同时避免将 `go/parser` 链接进运行时游戏构建。
- `schemadocs.Docs(pkg)`（位于 `github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs`）返回每个已发布 Schema 的包（如 `"cutscene"` 或 `"sceneformat"`）的同一份文档注释，取自构建时嵌入的副本，因此不带源码树发布的程序也能像已发布的 Schema 一样描述字段。`gameschema` 负责写出这份副本，副本过期时其 `-check` 会失败；从不调用 `Docs` 的程序不会链接它。
- `cutscene.Schema(version, opts)` 构建 `cutscene.v1.json` 或 `cutscene.v2.json`，包含 Go 类型无法表达的规则，`opts` 为零值时逐字节一致。`sceneformat.SceneSchema` 通过 `schemadocs` 描述字段，与 `scene.v4.json` 相同。
- `resource.Schema(opts)` 构建 `resource.v1.json`，即每种内置类型一个分支的 `oneOf`；`resource.KindSchema(kind, opts)` 单独构建其中一个分支，作为带自身 `definitions` 的根 Schema，供已知文件类型的工具使用，这样错误的键会针对该类型报告，而不是报告与所有分支都不匹配。`opts.Docs` 为 nil 时，两者都用 `schemadocs` 描述字段。插件类型没有 Schema。
- `Schema.Marshal()` 以固定的键顺序写出缩进的 JSON，相同的类型总是得到相同的字节。
- `Schema.Validate(v)` 和 `Schema.ValidateYAML(data)` 按 `Reflect` 写出的关键字检查值，返回 `*ValidationError`，列出每个问题及其 JSON Pointer 路径，例如 `/layers/0/objects/1/alpha: 1.5 is greater than the maximum 1`，或 `/layers/0/nmae: unknown key "nmae" (known keys: name, space, …)`。`ValidateYAML` 按语言服务器的方式读取 YAML：键是字符串，时间戳是字符串，合并键会被合并，同一映射中重复的键会报错，别名会在上限内展开。
