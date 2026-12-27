---
title: API 稳定性
description: 哪些包稳定、哪些仍是实验性的，以及它们会如何变化。
group: 参考
order: 204
---

模块中的每个包要么是稳定的，要么是实验性的。状态说明一个包在两次发布之间可能怎样变化、变化如何公布，以及应用有多长时间迁移掉它弃用的部分。

## 状态

**稳定**的包只会以应用能够预先安排的方式变化：

- 从 v1.0.0 起，稳定包在同一个主版本内保持导出 API 兼容，与[语义化版本](https://semver.org/lang/zh-CN/)和 Go 自身的[兼容性承诺](https://go.dev/doc/go1compat)所说的一致：不删除或重命名标识符，不改变签名，文档写明的行为保持不变。在不改变已有接口方法集时，新增方法、字段、函数和类型属于兼容的变化。给导出接口新增方法会让已有实现无法编译，因此属于破坏性变化。
- 在 v1.0.0 之前，语义化版本允许任何变化，而稳定包只在次版本（v0.x.0，从不在补丁版本）中破坏 API，并且要先把它删除或改变的部分弃用至少一个次版本，做法见[弃用](#弃用)。
- 稳定包不导入本模块的任何实验性包，所以实验性包的变化不会破坏它。

**实验性**的包仍在定型，通常是因为在等待 NSGo 的某个基础能力、某个格式决定，或者示例游戏中更多的使用：

- 实验性包可以在任何次版本中改变或删除 API 的任何部分，没有弃用期。补丁版本仍然只修复缺陷。
- 它的每一处 API 变化都会列在 `CHANGELOG.md` 中做出这一变化的版本下，所以升级时不会有意外。
- 应用可以使用实验性包；应当固定模块的版本，并在升级前阅读变更日志。

## 承诺涵盖的范围

- 包的导出 Go API：标识符、签名，以及文档注释写明的行为。
- 包自己定义的文本格式，例如它的 YAML 文件。每种格式都有 `version` 字段；稳定包会一直能加载它成为稳定包以来写出过的每个格式版本，并在加载时迁移；[升级项目](#升级项目)把项目的文件升级到当前版本。
- 包读取的其他工具的格式，例如 Tiled 和 LDtk 的地图、Aseprite 和 TexturePacker 的图集。稳定包会一直能读取它成为稳定包以来读取过的这些导出格式的每个版本。
- 对命令（`cmd` 目录）而言，是它的参数、选项、退出码和输出文件的格式。

不涵盖：

- `internal/` 下的包，其他模块无法导入它们。
- 文档注释说明为未指定的行为，以及依赖缺陷的行为：修复缺陷不算破坏性变化。
- 性能、内存分配次数和二进制体积，这些由[预算](package-size-budgets.md)跟踪，而不是承诺。
- 最低 Go 和 NSGo 版本，次版本可以提高它们；README 的兼容性表格列出了每个版本的要求。

## 升级项目

次版本可能提高实验性包所定义格式的版本，稳定包的格式也可能演进。升级模块后，在项目中运行 `go tool game migrate`：它把落后于引擎写出版本的项目文件（`game.yaml`、场景、过场动画、含版本 1 JSON / `.replay.json.gz` 的录像、界面屏幕、瓦片集、导入与来源附带文件以及 `mod.yaml`）逐个版本升级，并以规范形式写回，让这次升级成为审阅者能读懂的一个提交（见 [migrate](cli.md#migrate)）。在 CI 中运行 `go tool game migrate -check`，防止任何分支把旧版本带回来；用 `-to 格式=版本`（例如 `-to scene=3`）分阶段升级。文件只在仓库里升级一次，而不是由游戏在每次加载时升级；发布构建不会链接这些升级步骤。

包若不再读取某个旧版本，会在停止读取它的版本之前的某个发布中，在 `pkg/tooling/migrate` 中提供并注册从该版本升级的步骤，让 `game migrate` 总能把上一个次版本的项目向前升级。

## 包移动与 NSGo 类型

实验性包可以在次版本中移动到新的导入路径，但必须在 `CHANGELOG.md` 的 `### Changed` 下列出旧路径与新路径（并在 `internal/repocheck/api-moves.yaml` 中记录）。稳定包移动时，至少在一个次版本内保留旧导入路径，作为由类型别名和包装器组成的转发包，其包文档注释必须以 `Deprecated:` 开头并写明替代包；删除转发包时，遵循与删除其他稳定 API 相同的弃用周期。

稳定签名中的 NSGo 类型属于该包的兼容性契约：如果 NSGo 的类型变化破坏了稳定包的签名，这属于该包的破坏性变化。在 Go 允许的情况下（类型别名与包装器），旧签名必须在弃用周期内保持可用；在 Go 无法保留的情况下，提高最低 NSGo 版本的发布必须在 `### Changed` 下列出每一个受影响的包和标识符。实验性包可以在次版本中采用新的 NSGo 签名，但必须在变更日志的 `### Changed` 下写明。

每个实验性包的包文档注释开头都必须有一句话，写明它是实验性的并链接到本政策（`https://nsgo.games/docs/stability/`）。`TestStabilityTable` 会对照下表检查这句开头说明——也会在稳定包仍保留实验性提示时失败——从而确保 `go doc` 和 pkg.go.dev 显示的状态与网站一致。包转为稳定包的那个发布版本会移除这句话。

## 弃用

`check` 工作流比较拉取请求基线与头部的确定性 `apidiff` API 导出文件。稳定包的不兼容改动会使 CI 失败，除非受影响的每个标识符（或被删除的转发包）在上一个发布标签中已带有 `Deprecated:` 段落。实验性包的不兼容改动以及包的删除或移动，必须在 `.github/changelog.d` 片段的 `### Changed` 或 `### Removed` 下有一条用反引号写明包名的条目，例如 `` `editor` `` 或 `` `game/editor` ``，并会为拉取请求加上 `breaking` 标签。发布检查用同样的方式与上一个发布标签比较，在工作流摘要中打印完整报告，并把摘要插入发布说明的 `### Changed` 下。包移动记录在 `internal/repocheck/api-moves.yaml` 中。

稳定包替换或删除 API 的某一部分时：

1. 弃用它的版本在该标识符的文档注释中加入以 `Deprecated:` 开头的段落，写明改用什么，遵循 Go 的[弃用约定](https://go.dev/wiki/Deprecated)，这样 gopls、staticcheck 和 pkg.go.dev 都会标出对它的使用：

   ```go
   // DrawAll draws every sprite of the batch.
   //
   // Deprecated: Use Batch.Draw, which also orders the sprites by Z.
   func (b *Batch) DrawAll(d core.Drawing)
   ```

2. 同一个版本在 `CHANGELOG.md` 的 `### Deprecated` 下列出它，并附上跟踪它的 issue。
3. 被弃用的标识符在弃用它的版本之后，至少再完整保留一个次版本，行为不变：在 v0.4.0 中弃用的，最早在 v0.6.0 中删除。
4. 删除它的版本在 `CHANGELOG.md` 的 `### Removed` 下列出它。从 v1.0.0 起，稳定包在下一个主版本之前不删除任何东西。

发布本身的具体步骤——更新版本引用、合并变更日志片段、打标签以及标签上的自动化检查——见[发布](releasing.md)。

## 改变状态

- 包通过一个修改下表中对应行、移除其包文档注释中的实验性说明、在变更日志中写明、并且已有该包指南的拉取请求，在某个次版本中成为稳定包。它应当至少被 `examples` 中的一个示例游戏使用，并且只依赖稳定包。
- 稳定包不会退回实验性。设计不再适用时，由新的包，或者从 v1.0.0 起由新的主版本取代。
- 新的包从实验性开始。

## 包列表

路径相对于 `github.com/nsgo-dev`。模块中的一个测试会检查这张表，确保每个包恰好有一行。

每个包最初都是实验性的。实验性行表示其导出 API、文档说明的行为和包定义的文本格式仍可能在次版本中变化。当前使用契约见该行链接的指南，变化的发布与核查流程见[发布检查清单](releasing.md)。

| 包 | 状态 | 指南 |
| --- | --- | --- |
| `game/apps/accountsd` | 实验性 | [accounts](accounts.md) |
| `game/apps/analyticsd` | 实验性 | [liveops](liveops.md) |
| `game/apps/cloudsaved` | 实验性 | [cloudsave](cloudsave.md) |
| `game/apps/economyd` | 实验性 | [economy](economy.md) |
| `game/apps/editor` | 实验性 | [Scene Editor](editor.md) |
| `game/apps/launcher` | 实验性 | [启动器](launcher.md) |
| `game/apps/leaderboardd` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/cmd/game` | 实验性 | [Command Line](cli.md) |
| `game/cmd/nsgo-game` | 实验性 | [Command Line](cli.md) |
| `game/pkg/a11y` | 实验性 | [a11y](a11y.md) |
| `game/pkg/a11y/flash` | 实验性 | [a11y](a11y.md) |
| `game/pkg/ability` | 实验性 | [ability](ability.md) |
| `game/pkg/ai` | 稳定 | [ai](ai.md) |
| `game/pkg/ai/cover3d` | 实验性 | [ai](ai.md) |
| `game/pkg/ai/perception3d` | 实验性 | [ai](ai.md) |
| `game/pkg/ai/smart3d` | 实验性 | [ai](ai.md) |
| `game/pkg/ai/tactical3d` | 实验性 | [ai](ai.md) |
| `game/pkg/anim3d` | 实验性 | [anim3d](anim3d.md) |
| `game/pkg/animclip` | 实验性 | [animclip](animclip.md) |
| `game/pkg/assets` | 实验性 | [assets](assets.md) |
| `game/pkg/assets/remote` | 实验性 | [assets](assets.md) |
| `game/pkg/assets/remotefile` | 实验性 | [assets](assets.md) |
| `game/pkg/battle` | 实验性 | [battle](battle.md) |
| `game/pkg/bullets` | 实验性 | [bullets](bullets.md) |
| `game/pkg/camera` | 实验性 | [scene3d](scene3d.md) |
| `game/pkg/cards` | 实验性 | [cards](cards.md) |
| `game/pkg/cards/deck` | 实验性 | [cards](cards.md) |
| `game/pkg/cues` | 实验性 | [cues](cues.md) |
| `game/pkg/cues/cuefx` | 实验性 | [cues](cues.md) |
| `game/pkg/cutscene` | 实验性 | [cutscene](cutscene.md) |
| `game/pkg/datatable` | 实验性 | [datatable](datatable.md) |
| `game/pkg/datatable/datatablewatch` | 实验性 | [datatable](datatable.md) |
| `game/pkg/dialogue` | 稳定 | [dialogue](dialogue.md) |
| `game/pkg/editor` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/agentdir` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/diaglog` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/editorcmd` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/editormcp` | 实验性 | [mcp](mcp.md) |
| `game/pkg/editor/keychain` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/scriptplugin` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/theme` | 实验性 | [editor](editor.md) |
| `game/pkg/editor/thumbcache` | 实验性 | [editor](editor.md) |
| `game/pkg/entities` | 实验性 | [entities](entities.md) |
| `game/pkg/expr` | 稳定 | [expr](expr.md) |
| `game/pkg/farming` | 实验性 | [farming](farming.md) |
| `game/pkg/fighting` | 实验性 | [fighting](fighting.md) |
| `game/pkg/flow` | 稳定 | [flow](flow.md) |
| `game/pkg/fluid3d` | 实验性 | [render3d](render3d.md) |
| `game/pkg/fluid3d/gpufluid` | 实验性 | [render3d](render3d.md) |
| `game/pkg/fog` | 实验性 | [fog](fog.md) |
| `game/pkg/framedata` | 实验性 | [framedata](framedata.md) |
| `game/pkg/gameloop` | 稳定 | [Loop](loop.md) |
| `game/pkg/gameplugin` | 实验性 | [插件](plugins.md) |
| `game/pkg/gameplugin/devplugin` | 实验性 | [插件](plugins.md) |
| `game/pkg/gameplugin/manifest` | 实验性 | [插件](plugins.md) |
| `game/pkg/gametest` | 实验性 | [gametest](gametest.md) |
| `game/pkg/gametime` | 实验性 | [gametime](gametime.md) |
| `game/pkg/gametime/daynight3d` | 实验性 | [gametime](gametime.md) |
| `game/pkg/gameui` | 实验性 | [gameui](gameui.md) |
| `game/pkg/gameui/gamewidget` | 实验性 | [gameui](gameui.md) |
| `game/pkg/gltf` | 实验性 | [3D Models from Blender](3d-models-blender.md) |
| `game/pkg/gltf/meshopt` | 实验性 | [3D Models from Blender](3d-models-blender.md) |
| `game/pkg/hostbridge` | 实验性 | [shipping](shipping.md) |
| `game/pkg/idle` | 实验性 | [idle](idle.md) |
| `game/pkg/importsettings` | 实验性 | [Command Line](cli.md) |
| `game/pkg/input` | 稳定 | [input](input.md) |
| `game/pkg/inventory` | 实验性 | [inventory](inventory.md) |
| `game/pkg/jsonschema` | 实验性 | [YAML 文件的 Schema](schemas.md) |
| `game/pkg/jsonschema/schemadocs` | 实验性 | [YAML 文件的 Schema](schemas.md) |
| `game/pkg/jsonschema/sourcedocs` | 实验性 | [YAML 文件的 Schema](schemas.md) |
| `game/pkg/ktx2` | 实验性 | [render3d](render3d.md) |
| `game/pkg/l10n` | 实验性 | [l10n](l10n.md) |
| `game/pkg/launcher` | 实验性 | [启动器](launcher.md) |
| `game/pkg/lfs` | 实验性 | [assets](assets.md) |
| `game/pkg/lights2d` | 实验性 | [lights2d](lights2d.md) |
| `game/pkg/loaderr` | 稳定 | [Errors](errors.md) |
| `game/pkg/loot` | 实验性 | [loot](loot.md) |
| `game/pkg/match3` | 实验性 | [match3](match3.md) |
| `game/pkg/math2d` | 稳定 | [math2d](math2d.md) |
| `game/pkg/math3d` | 稳定 | [math3d](math3d.md) |
| `game/pkg/mcp` | 实验性 | [mcp](mcp.md) |
| `game/pkg/mcp/mcp3d` | 实验性 | [mcp](mcp.md) |
| `game/pkg/mcp/mcpui` | 实验性 | [mcp](mcp.md) |
| `game/pkg/mempool` | 实验性 | [mempool](mempool.md) |
| `game/pkg/mergegame` | 实验性 | [mergegame](mergegame.md) |
| `game/pkg/mesh3d` | 实验性 | [render3d](render3d.md) |
| `game/pkg/modding` | 实验性 | [modding](modding.md) |
| `game/pkg/modding/modstd` | 实验性 | [modding](modding.md) |
| `game/pkg/modding/modsurface` | 实验性 | [modding](modding.md) |
| `game/pkg/modding/modtest` | 实验性 | [modding](modding.md) |
| `game/pkg/motion` | 实验性 | [scene](scene.md) |
| `game/pkg/online/accounts` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/accountwire` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/authtoken` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/identity` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/pgstore` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/sqlitestore` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/sqlstore` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/accounts/storetest` | 实验性 | [accounts](accounts.md) |
| `game/pkg/online/achievements` | 实验性 | [achievements](achievements.md) |
| `game/pkg/online/admin` | 实验性 | [admin](admin.md) |
| `game/pkg/online/admin/console` | 实验性 | [admin](admin.md) |
| `game/pkg/online/antiaddiction` | 实验性 | [在中国大陆发布](shipping-china.md) |
| `game/pkg/online/antiaddiction/nppa` | 实验性 | [在中国大陆发布](shipping-china.md) |
| `game/pkg/online/audit` | 实验性 | [gameserver](gameserver.md) |
| `game/pkg/online/backend` | 实验性 | [backend](backend.md) |
| `game/pkg/online/cloudsave` | 实验性 | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/pgstore` | 实验性 | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/sqlitestore` | 实验性 | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/sqlstore` | 实验性 | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/storetest` | 实验性 | [cloudsave](cloudsave.md) |
| `game/pkg/online/economy` | 实验性 | [economy](economy.md) |
| `game/pkg/online/economy/pgstore` | 实验性 | [economy](economy.md) |
| `game/pkg/online/economy/sqlitestore` | 实验性 | [economy](economy.md) |
| `game/pkg/online/economy/sqlstore` | 实验性 | [economy](economy.md) |
| `game/pkg/online/economy/storetest` | 实验性 | [economy](economy.md) |
| `game/pkg/online/eos` | 实验性 | [eos](epic.md) |
| `game/pkg/online/gameserver` | 实验性 | [gameserver](gameserver.md) |
| `game/pkg/online/gameserver/loadtest` | 实验性 | [gameserver](gameserver.md) |
| `game/pkg/online/httpfetch` | 实验性 | [httpfetch](httpfetch.md) |
| `game/pkg/online/lan` | 实验性 | [lan](lan.md) |
| `game/pkg/online/leaderboard` | 实验性 | [leaderboard](leaderboard.md) |
| `game/pkg/online/leaderboard/selfhost` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/client` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/pgstore` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/sqlitestore` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/sqlstore` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/storetest` | 实验性 | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/liveops` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/analytics` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/analytics/pgstore` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/consent` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/crashreport` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/inbox` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/inbox/storetest` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/remoteconfig` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/liveops/schedule` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/netplay` | 实验性 | [netplay](netplay.md) |
| `game/pkg/online/netplay/lagcomp` | 实验性 | [netplay](netplay.md) |
| `game/pkg/online/netplay/roomstate` | 实验性 | [netplay](netplay.md) |
| `game/pkg/online/netplay/wire` | 实验性 | [netplay/wire](netplay-wire.md) |
| `game/pkg/online/netplay/worldsync` | 实验性 | [netplay](netplay.md) |
| `game/pkg/online/portmap` | 实验性 | [portmap](portmap.md) |
| `game/pkg/online/presence` | 实验性 | [presence](presence.md) |
| `game/pkg/online/realtime` | 实验性 | [social](social.md) |
| `game/pkg/online/realtime/client` | 实验性 | [social](social.md) |
| `game/pkg/online/realtime/pgstore` | 实验性 | [social](social.md) |
| `game/pkg/online/realtime/sqlitestore` | 实验性 | [social](social.md) |
| `game/pkg/online/realtime/sqlstore` | 实验性 | [social](social.md) |
| `game/pkg/online/realtime/storetest` | 实验性 | [social](social.md) |
| `game/pkg/online/records` | 实验性 | [records](records.md) |
| `game/pkg/online/servicehealth` | 实验性 | [部署后端服务](backend-deploy.md) |
| `game/pkg/online/social` | 实验性 | [social](social.md) |
| `game/pkg/online/social/pgstore` | 实验性 | [social](social.md) |
| `game/pkg/online/social/sqlitestore` | 实验性 | [social](social.md) |
| `game/pkg/online/social/sqlstore` | 实验性 | [social](social.md) |
| `game/pkg/online/social/storetest` | 实验性 | [social](social.md) |
| `game/pkg/online/steam` | 实验性 | [steam](steam-stats.md) |
| `game/pkg/online/steamworks` | 实验性 | [steamworks](steamworks.md) |
| `game/pkg/online/storeverify` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/pgstore` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/sqlitestore` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/sqlstore` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/storetest` | 实验性 | [liveops](liveops.md) |
| `game/pkg/online/voice` | 实验性 | [voice](voice.md) |
| `game/pkg/online/wsclient` | 实验性 | [wsclient](wsclient.md) |
| `game/pkg/particles` | 实验性 | [particles](particles.md) |
| `game/pkg/pathfind` | 稳定 | [pathfind](pathfind.md) |
| `game/pkg/pathfind/navbake` | 实验性 | [navbake](navbake.md) |
| `game/pkg/pathfind3d` | 实验性 | [pathfind3d](pathfind3d.md) |
| `game/pkg/pathfind3d/navbake3d` | 实验性 | [navbake3d](navbake3d.md) |
| `game/pkg/physics` | 稳定 | [physics](physics.md) |
| `game/pkg/physics3d` | 实验性 | [physics3d](physics3d.md) |
| `game/pkg/physics3d/gpuxpbd` | 实验性 | [physics3d](physics3d.md) |
| `game/pkg/physics3d/physics3ddebug` | 实验性 | [physics3d](physics3d.md) |
| `game/pkg/physics3d/physics3dgltf` | 实验性 | [physics3d](physics3d.md) |
| `game/pkg/pixelfx` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/arcane` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/critters` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/explosions` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/fire` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/holy` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/ice` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/impacts` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/lightning` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/melee` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/moves` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/nature` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/pickups` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/projectiles` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/scifi` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/shadow` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/spawn` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/status` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/transitions` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/ui` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/water` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/weather` | 实验性 | [pixelfx](pixelfx.md) |
| `game/pkg/placeholder` | 实验性 | [Placeholder Assets](placeholder.md) |
| `game/pkg/placement` | 实验性 | [placement](placement.md) |
| `game/pkg/placement/gridmapterrain` | 实验性 | [placement](placement.md) |
| `game/pkg/placement/tileterrain` | 实验性 | [placement](placement.md) |
| `game/pkg/platformer` | 实验性 | [platformer](platformer.md) |
| `game/pkg/postfx` | 实验性 | [postfx](postfx.md) |
| `game/pkg/procgen` | 实验性 | [procgen](procgen.md) |
| `game/pkg/proctex` | 实验性 | [resources](resources.md) |
| `game/pkg/progression` | 实验性 | [progression](progression.md) |
| `game/pkg/project` | 实验性 | [Project File](project.md) |
| `game/pkg/quality` | 实验性 | [quality](quality.md) |
| `game/pkg/quality/qualitylevel` | 实验性 | [quality](quality.md) |
| `game/pkg/quest` | 实验性 | [quest](quest.md) |
| `game/pkg/random` | 稳定 | [Determinism](determinism.md) |
| `game/pkg/random/randomtest` | 实验性 | [Determinism](determinism.md) |
| `game/pkg/render3d` | 实验性 | [render3d](render3d.md) |
| `game/pkg/render3d/lightbake` | 实验性 | [render3d](render3d.md) |
| `game/pkg/replay` | 实验性 | [replay](replay.md) |
| `game/pkg/resource` | 实验性 | [resources](resources.md) |
| `game/pkg/resource/interp` | 实验性 | [resources](resources.md) |
| `game/pkg/rhythm` | 实验性 | [rhythm](rhythm.md) |
| `game/pkg/rooms` | 实验性 | [rooms](rooms.md) |
| `game/pkg/rpgdata` | 实验性 | [rpgdata](rpgdata.md) |
| `game/pkg/rts` | 实验性 | [rts](rts.md) |
| `game/pkg/save` | 稳定 | [save](save.md) |
| `game/pkg/save/savepart` | 稳定 | [save](save.md) |
| `game/pkg/save/savetest` | 实验性 | [save](save.md) |
| `game/pkg/scene` | 稳定 | [scene](scene.md) |
| `game/pkg/scene3d` | 实验性 | [scene3d](scene3d.md) |
| `game/pkg/sceneformat` | 实验性 | [editor](editor.md) |
| `game/pkg/scenemodel` | 实验性 | [scenemodel](scenemodel.md) |
| `game/pkg/screen` | 稳定 | [screen](screen.md) |
| `game/pkg/sessionstats` | 实验性 | [sessionstats](sessionstats.md) |
| `game/pkg/skeletal` | 实验性 | [skeletal](skeletal.md) |
| `game/pkg/softraster` | 实验性 | [softraster](softraster.md) |
| `game/pkg/sound` | 稳定 | [sound](sound.md) |
| `game/pkg/sound/acoustics3d` | 实验性 | [sound](sound.md) |
| `game/pkg/spatial` | 稳定 | [spatial](spatial.md) |
| `game/pkg/spatial/index` | 实验性 | [spatial](spatial.md) |
| `game/pkg/spawn` | 实验性 | [spawn](spawn.md) |
| `game/pkg/sprite` | 稳定 | [sprite](sprite.md) |
| `game/pkg/statedump` | 实验性 | [statedump](statedump.md) |
| `game/pkg/stats` | 实验性 | [stats](stats.md) |
| `game/pkg/tags` | 实验性 | [tags](tags.md) |
| `game/pkg/text` | 实验性 | [text](text.md) |
| `game/pkg/tilemap` | 稳定 | [tilemap](tilemap.md) |
| `game/pkg/tilemap/tileshape` | 实验性 | [tileshape](tileshape.md) |
| `game/pkg/tooling/assetbuild` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/assetcheck` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/assets` | 实验性 | [assets](assets.md) |
| `game/pkg/tooling/atlaspack` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/audioconv` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/bench` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/credits` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/devstate` | 实验性 | [文件格式](formats.md) |
| `game/pkg/tooling/dlc` | 实验性 | [assets](assets.md) |
| `game/pkg/tooling/gamedebug` | 实验性 | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/gamedebug/categories` | 实验性 | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/gamedebug/netdebug` | 实验性 | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/genjob` | 实验性 | [editor](editor.md) |
| `game/pkg/tooling/genparams` | 实验性 |  |
| `game/pkg/tooling/godebug` | 实验性 | [editor](editor.md) |
| `game/pkg/tooling/hotreload` | 实验性 | [资源](resources.md) |
| `game/pkg/tooling/library` | 实验性 | [资源与插件库](library.md) |
| `game/pkg/tooling/manifest` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/migrate` | 实验性 | [命令行](cli.md) |
| `game/pkg/tooling/playtest` | 实验性 | [playtest](playtest.md) |
| `game/pkg/tooling/refs` | 实验性 | [核心包](packages.md) |
| `game/pkg/tooling/sizecheck` | 实验性 | [Package Size Budgets](package-size-budgets.md) |
| `game/pkg/tooling/spriteframes` | 实验性 | [assets](assets.md) |
| `game/pkg/tooling/storecapture` | 实验性 | [构建与发布](shipping.md) |
| `game/pkg/tooling/storecapture/capturetest` | 实验性 | [项目模板](templates.md) |
| `game/pkg/tooling/templatemeta` | 实验性 | [项目模板](templates.md) |
| `game/pkg/tooling/texseam` | 实验性 | [assets](assets.md) |
| `game/pkg/tween` | 稳定 | [tween](tween.md) |
| `game/pkg/undo` | 实验性 | [undo](undo.md) |
| `game/pkg/vehicle3d` | 实验性 | [vehicle3d](vehicle3d.md) |
| `game/pkg/vn` | 实验性 | [vn](vn.md) |
| `game/pkg/voxel` | 实验性 | [voxel](voxel.md) |
| `game/pkg/world3d` | 实验性 | [world3d](world3d.md) |
| `game/pkg/world3d/csg` | 实验性 | [world3d](world3d.md) |
| `game/pkg/world3d/tilemapstream` | 实验性 | [tilemap](tilemap.md) |
| `game/pkg/worldmap` | 实验性 | [worldmap](worldmap.md) |
| `game/skills` | 实验性 | [Agent Skill](agent-skill.md) |
