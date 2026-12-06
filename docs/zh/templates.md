# 项目模板

新项目从一个模板开始：模板是一个小而完整的游戏，在你改动任何一行之前就能构建、运行并通过测试。`game new` 把模板写入一个新目录，NSGo 自带的 `nsgo init -template` 则从模板的 Go 模块写出同样的文件。课堂或 Game Jam 使用[教学与 Game Jam](teaching-and-jams.md)清单。将模板发展为可发布游戏时，可按[无障碍指南](accessibility-guide.md)端到端接入 `gameui.SettingsMenu`、`a11y.Assist`、字幕与特效控制（`shmup2d` 和 `fighting2d` 已内置一套可直接参照的实现，推广到每个模板跟踪于 [#1783](https://github.com/nsgo-dev/game/issues/1783)）。模板使用的测试层次见[测试游戏](testing.md)。

可以先查看[游戏类型指南](genres.md)，按类型选择起点，并了解每个模板使用的包和示例。

每个生成的项目都包含 [`AGENTS.md`](../../template/AGENTS.md)，其中是项目规则，还包含供 Claude Code 使用、导入它的 [`CLAUDE.md`](../../template/CLAUDE.md)。编辑前先阅读这些文件。运行一次 `go tool game mcp install`，即可在项目级 Claude Code 和 Codex 配置文件中注册编辑器与运行中游戏的 MCP 服务器，然后使用 `go tool nsgo dev -automation` 在游戏运行时公开桥接。

首次启动门是最小但完整的无障碍切片。应在启动音频前把 `gameui.FirstLaunchSettings.View` 挂到标题画面上方，让 `gameui.SettingsMenu` 与 `a11y.NewAssistFromSettings` 共用同一个 `save.DefaultSettingsStore`，并把**更多选项**连接到设置菜单的无障碍标签页。继续操作会开启字幕并记录完成标记，后续启动即可直接进入标题画面。每个模板都应从暂停菜单提供同一个入口，并保证键盘、手柄和触摸都能一键完成该流程。[`shmup2d`](template-shmup2d.md) 和 [`fighting2d`](template-fighting2d.md) 模板在各自的 `settings.go` 中完成了以上全部接入，`settings_test.go` 中的测试会用键盘、手柄和触摸从标题和暂停画面打开设置菜单，并检查设置在重启后仍然保留；`fighting2d` 还会把 Controls 标签页的按键绑定同时应用到两名本地玩家。

## 现有模板

| 模板 | 内容 | `nsgo init -template` 模块 |
| --- | --- | --- |
| `starter` | 一个点击得分的 2D 游戏：固定步长循环上的动画精灵、包含英文和简体中文字符串表的原生 HUD，以及无头测试，是最小的起步项目。默认模板。 | `github.com/nsgo-dev/game/template` |
| `action3d` | 第三人称 3D 动作冒险：环绕相机、由状态机混合的奔跑、跳跃和攻击动画、近战敌人，以及打开通往目标的大门的钥匙（[说明](template-action3d.md)）。 | `github.com/nsgo-dev/game/template/action3d` |
| `cards2d` | [Suit Ladders](template-cards2d.md)，一款支持拖放卡牌的单人纸牌游戏。牌组和牌桌写在 YAML 中，牌局有编号，遇到新版存档或写入失败时会显示本地化提示。 | `github.com/nsgo-dev/game/template/cards2d` |
| `coop2d` | 1 到 4 人的联网 2D 协作房间：房间码和邀请链接、WebSocket 服务器上的权威固定 tick、玩家在场地里移动且每人有自己的视图、共同目标、宽限期内刷新后重新加入、队友站到附近救起倒地玩家和单人重生，调优写在 YAML 里，带专用服务器模式和基于真实连接的无头测试（[说明](template-coop2d.md)）。 | `github.com/nsgo-dev/game/template/coop2d` |
| `farm2d` | [蓟花农场](template-farm2d.md)，农场与生活模拟：28 天一季的昼夜时钟和强制结束的一天、浇水一天才长一阶段且过季枯萎的三种作物、锄头、水壶和镰刀、夜间结算并显示当天收入的出货箱、按营业时间开门的商店、按日程行动并有礼物偏好的村民、工作台的两个配方和每天早上的存档，日历、作物、物品、配方和日程都写在 YAML 里。 | `github.com/nsgo-dev/game/template/farm2d` |
| `fighting2d` | 一对一的 2D 格斗游戏：两名原创角色，有搓招触发的必杀技、连段、上下段防御、回合和计时，可对战电脑或第二名玩家，用键盘、手柄或触屏操作。详见[格斗游戏模板](template-fighting2d.md)。 | `github.com/nsgo-dev/game/template/fighting2d` |
| `fps3d` | 一个 3D 第一人称射击竞技场：即时命中和弹体两种武器，用 `ai` 和 `physics3d` 实现会巡逻、搜寻和射击的敌人，生命和弹药拾取物，以及三波要清除的敌人，可用键盘鼠标、游戏手柄或触屏游玩。详见 [fps3d 模板](template-fps3d.md)。 | `github.com/nsgo-dev/game/template/fps3d` |
| `idle` | 一个放置游戏：生产器、升级、大数、回来时结算离线进度和转生，有胜有负。模板包含中英文 HUD 和提示卡片字符串表；详见[放置游戏模板](template-idle.md)。 | `github.com/nsgo-dev/game/template/idle` |
| `league2d` | [积分联赛](template-league2d.md)，带在线排行榜的竖屏街机冲分游戏：60 秒一局、连击让节奏加快、本机最高分、总榜和周榜的前十名以及玩家自己的名次、首次游玩自动创建游客账号、离线游玩并在下次连上时提交最高分，以及运行账号服务和自托管排行榜的 `-serve` 模式，带针对真实服务器的无头测试。 | `github.com/nsgo-dev/game/template/league2d` |
| `match3` | Gem Garden，一个三消解谜游戏：关卡地图上两个关卡包共二十关，有分数、收集颜色和清除果冻目标，直线与炸弹宝石及其组合，木箱和冰块，每关三颗星，随时间恢复的五条生命，以及用游戏中赚到的金币购买的道具和步数用完时的续关。可用触屏、鼠标、键盘和手柄游玩（[说明](template-match3.md)）。 | `github.com/nsgo-dev/game/template/match3` |
| `merge2d` | [Market Garden](template-merge2d.md)，一个 7×9 竖屏棋盘上的合并游戏：三条八级合成链，两个消耗体力并会重新充能的生成器，同时显示三个订单、支付金币和经验的订单栏，暂存区，逐级开放更多棋盘的等级，可撤销的出售，以及关闭期间也每两分钟恢复一点的体力，全部数据来自带版本号的 YAML。可用触屏、鼠标、键盘和手柄游玩。 | `github.com/nsgo-dev/game/template/merge2d` |
| `metroidvania2d` | 一个银河恶魔城游戏（[说明](template-metroidvania2d.md)）：两个区域共十二个房间，需要折返探索；`data/abilities.yaml` 中的二段跳和冲刺可以打开封印门和裂墙；存档点把所在房间、能力、物品和地图状态存进同一个存档；HUD 小地图和暂停时的世界地图显示每个区域已探索的房间。可用键盘、手柄或触屏操作。 | `github.com/nsgo-dev/game/template/metroidvania2d` |
| `tap2d` | 面向手机、网页门户和小游戏的一触式无尽游戏：确定性的 YAML 难度曲线、每次点击的触觉反馈、一帧即时重试、带可选 `liveops.Ads` 激励续关与频控插屏钩子的游戏结束界面、保存的最高分、CI 网页体积与启动预算和竖屏画布。[tap2d 模板](template-tap2d.md)提供本地化的游戏结束与存档失败提示。 | `github.com/nsgo-dev/game/template/tap2d` |
| `physics2d` | [Topple Yard](template-physics2d.md)，一个 2D 物理解谜游戏：拉动弹弓击倒木头、石头和玻璃搭成的结构，扯断绳索和铰链并清除所有目标，带点状弹道预览、YAML 定义的两组共十二关、按发射次数评星和进度存档，可用触屏、鼠标、键盘或手柄操作。 | `github.com/nsgo-dev/game/template/physics2d` |
| `platformer2d` | 一个横版平台跳跃游戏（[说明](template-platformer2d.md)）：带土狼时间和跳跃缓冲的控制器、三个各有相机边界的房间、尖刺、深坑、可收集的火花、一个检查点和一个终点，可用键盘、手柄或触屏操作。 | `github.com/nsgo-dev/game/template/platformer2d` |
| `puzzle2d` | Spark Slide，一个 2D 网格解谜游戏：让火花在棋盘上滑行、点亮每一盏灯，关卡用 YAML 定义，支持撤销和重做、步数上限、每关星级，以及保存进度的选关界面。可用键盘、手柄、触屏和鼠标游玩，并提供本地化的[存档提示](template-puzzle2d.md#保存进度)。 | `github.com/nsgo-dev/game/template/puzzle2d` |
| `racing3d` | 一个 3D 赛车游戏：在封闭赛道上与沿赛车线行驶的对手比赛两圈，包含射线车辆、检查点、倒计时、最佳圈幽灵车和结算画面，可用键盘、手柄或触屏操作。[3D 赛车模板](template-racing3d.md) | `github.com/nsgo-dev/game/template/racing3d` |
| `rhythm` | Pulse Lanes，一个四轨道节奏游戏：谱面用 YAML 写在节拍图上，音乐时钟让音符与音乐保持同步，有 Perfect、Great、Good 和 Miss 判定、连击、分数、评级，以及决定通关或失败的能量条，音频和画面延迟校准按设备保存，最佳成绩保存失败时会显示本地化提示。键盘、手柄、触屏和鼠标都能玩（[指南](template-rhythm.md)）。 | `github.com/nsgo-dev/game/template/rhythm` |
| `roguelike2d` | 一个回合制 roguelike（[指南](template-roguelike2d.md)）：五层由本局种子生成的 BSP 房间与洞穴、撞击即攻击的战斗、带保底的加权掉落、带装备与限时药剂的属性、按回合冷却的饮药与横扫两个技能、永久死亡和本局总结，可用键盘、手柄或触屏游玩。启动时会提示各槽位的[存档恢复](template-roguelike2d.md#恢复存档)结果。 | `github.com/nsgo-dev/game/template/roguelike2d` |
| `rpg2d` | 一个俯视角 RPG：可以行走的小镇和草地、带分支对话的人物、带装备的物品栏、一个任务、回合制战斗和三个存档槽。[指南](template-rpg2d.md)。 | `github.com/nsgo-dev/game/template/rpg2d` |
| `rts2d` | 一场 2D 即时战略遭遇战：采集水晶、建造兵营、训练三种单位并摧毁电脑对手的总部，带战争迷雾、框选、编队以及键盘、手柄和触屏操作（[指南](template-rts2d.md)）。 | `github.com/nsgo-dev/game/template/rts2d` |
| `shell2d` | [彗星捕手](template-shell2d.md)：一个把游戏作为其中一页的普通 NSGo 应用：主页、设置、统计和制作人员页面由 NSGo 的 `ui` 控件组成，放在 `base.Nav` 栈上；躲避与收集的街机小游戏是其中一个路由，被其他页面覆盖时暂停循环和混音器，未完成的一局保留给“继续”，并读取设置页写入的设置。可用触屏、鼠标、键盘和手柄游玩。 | `github.com/nsgo-dev/game/template/shell2d` |
| `shmup2d` | 一个纵向卷轴射击游戏：YAML 写的敌机波次和关卡、弹幕、强化道具、炸弹、三个阶段的 Boss、残机和分数，可用键盘、鼠标、手柄或触屏操作（[指南](template-shmup2d.md)）。 | `github.com/nsgo-dev/game/template/shmup2d` |
| `survivors2d` | 一个割草生存游戏：十分钟的一关、不断壮大的敌群、自动攻击的武器、经验宝石、可进化的升级三选一、精英宝箱和最终 Boss，可用键盘、手柄或触屏摇杆操作（[指南](template-survivors2d.md)）。 | `github.com/nsgo-dev/game/template/survivors2d` |
| `towerdefense2d` | 一个 2D 塔防游戏：在敌人沿着行进的道路旁建造可升级的防御塔，波次写在 YAML 里，有金钱和生命，可用键盘、手柄或触摸操作；[塔防模板](template-towerdefense2d.md)介绍了它。 | `github.com/nsgo-dev/game/template/towerdefense2d` |
| `versus2d` | 带回滚网络同步的在线一对一 2D 对决：带快照和校验和的确定性整数模拟、经由同一程序以 `-serve` 提供的中继使用房间码和邀请链接、准备确认、再战、对手断线时判负、网络同步面板，以及单设备本地双人对战，可用键盘、手柄或触屏操作（[指南](template-versus2d.md)）。 | `github.com/nsgo-dev/game/template/versus2d` |
| `visualnovel` | 一部分支短篇视觉小说：两个角色、代码绘制的背景、改变结局的选项、对话记录、自动与快进模式、存档槽和两种语言（[指南](template-visualnovel.md)）。 | `github.com/nsgo-dev/game/template/visualnovel` |

`go run github.com/nsgo-dev/game/cmd/game@latest new -list` 由命令自身打印同样的列表，默认模板排在最前。

每个模板都在 `nsgo.yaml` 中设置了与首帧一致的 `launch_screen.background` 及暗色值，避免 iOS 和 Android 12+ 启动时闪过明亮或平台默认画面。每个模板都有测试在启动背景与首帧颜色不一致时失败。游戏有标志时可再添加透明的 `image`。

## 用模板创建项目

```sh
go run github.com/nsgo-dev/game/cmd/game@latest new -list
go run github.com/nsgo-dev/game/cmd/game@latest new -template starter mygame
```

在创建好的项目内，使用 `go tool game <command>` 运行各个子命令（见[命令行](cli.md#安装)）。

不加 `-template` 时，`game new` 使用 `starter`。不在列表中的名称会被拒绝，并列出现有的模板名。`game` 的 shell 补全（见[命令行](cli.md#completion)）会用同样的名称补全 `-template`。其他参数见[命令行](cli.md#new)。

### 复制已有项目

`game new -from <directory> <dir>` 从另一个游戏项目的副本而不是模板开始新项目：可以是本仓库检出中的示例，例如 `examples/caverun`，也可以是你自己的游戏或模板包。来源目录必须包含 `go.mod`、`nsgo.yaml` 和 `game.yaml`；`-from` 与 `-template` 不能同时使用。生成的 `origin.digest` 使用与 `game library digest` 相同的文件列表算法，记录复制并渲染后的文件的 SHA-256 摘要。

副本会换成新项目的模块、名称和 id：`go.mod` 写入 `-module`（或由名称推出）的模块，对来源模块中各个包的导入都改成新模块，`go.mod` 去掉指向本地目录的 `replace` 指令（例如示例中的 `replace github.com/nsgo-dev/game => ../..`），`game.yaml` 和 `nsgo.yaml` 的 `name` 与 `id` 按模板的方式设置。以 `.tmpl` 结尾的文件按模板文件的方式渲染。

属于来源机器的文件不会复制：`.git`、`.nsgo`、`.DS_Store`、`.env*`、`go.work` 和 `go.work.sum`、`node_modules`、根目录下的 `dist`、`*.tmp` 和 `*.local`，以及签名材料和密钥（`*.pem`、`*.key`、`*.p8`、`*.p12`、`*.pfx`、`*.jks`、`*.keystore`、`*.mobileprovision`、`keystore.properties`、`id_rsa*` 和 `id_ed25519*`）。来源中的符号链接或其他特殊文件会在写入任何文件之前中止复制。

新的 `game.yaml` 在 `origin` 中记录来源（见[项目文件](project.md)）：带有 `pack.yaml` 的目录 `kind` 为 `pack`，`github.com/nsgo-dev/game/examples` 下的模块为 `example`，其他为 `directory`；`source` 是来源的模块路径。用模板创建的项目记录 `kind: template`，以及模板的模块和名称。

NSGo 自带的命令不需要 `game` 工具，也能从模板的模块写出项目，这需要支持 [Go 模块模板](https://nsgo.dev/zh/docs/getting-started/#来自-go-模块的模板)的 NSGo 命令，例如安装好的 v0.4.0 或更新版本的 `nsgo`（[命令行](cli.md#安装)）：


```sh
nsgo init -template github.com/nsgo-dev/game/template -module example.com/mygame mygame
```

每个模板使用上表列出的模块，加上 `@<version>` 可以固定版本。这样写出的 `game.yaml` 和 `nsgo.yaml` 保留模板自己的游戏名称和标识符，需要你自己修改；而 `game new` 会按目录名或 `-name` 设置它们。

## 模板的目录结构

每个模板都是本仓库中一个独立的 Go 模块，因为 `nsgo init -template` 写出的是所给模块根目录下的 `template` 目录。`starter` 就是 `template/` 模块本身；其他每个模板都是 `template/<name>/` 中的模块 `github.com/nsgo-dev/game/template/<name>`：

```text
template/
├─ go.mod                     module github.com/nsgo-dev/game/template
├─ template/                  starter
└─ <name>/
   ├─ go.mod                  module github.com/nsgo-dev/game/template/<name>
   └─ template/               <name> 模板
      ├─ go.mod.tmpl
      ├─ go.sum
      ├─ game.yaml
      ├─ template.yaml
      ├─ nsgo.yaml
      ├─ main.go
      ├─ …_test.go
      ├─ README.md
      ├─ .gitattributes
      ├─ .gitignore
      └─ .github/
         └─ workflows/
            └─ ci.yml
internal/gamecli/
├─ templates.go               注册表：每个模板一条
└─ _templates/projects/
   ├─ starter/                template/template 的副本
   └─ <name>/                 template/<name>/template 的副本
```

`game new` 嵌入 `_templates/projects` 下的副本，所以它在模块缓存中、没有本仓库时也能工作。仓库的 `go.work` 使用每个模板模块，因此在检出的仓库中，`go tool nsgo dev ./template/<name>/template` 运行某个模板，`go tool nsgo test ./template/<name>/template` 用本地的游戏层测试它。

## 新增模板

新增一个模板用一个单独的 pull request：

1. 创建模块：`template/<name>/go.mod` 声明 `module github.com/nsgo-dev/game/template/<name>`，`go` 行与 `template/go.mod` 相同，项目放在 `template/<name>/template/`。名称只能用小写字母、数字和 `-`，以字母开头，且不能是 `template`。
2. 把 `./template/<name>` 加入 `go.work` 的 `use` 列表。
3. 在 `internal/gamecli` 中把项目复制进 `game` 命令包：`cp -R ../../template/<name>/template _templates/projects/<name>`。
4. 编写模板的 [`template.yaml`](#模板清单)，其中 `id: <name>`，`summary.en` 用一行英文说明这是什么游戏；再在 `internal/gamecli/templates.go` 的 `projectTemplates` 中加一条：`newProjectTemplate("<name>", templateModuleRoot+"/<name>")`，并运行 `bun run generate:showcase` 保持 `website/src/content/showcase.templates.generated.ts` 同步。
5. 在 `docs/en/templates.md` 和 `docs/zh/templates.md` 上面的表格中为模板各加一行，并在 `changelog.d/` 下加一个片段。

`template/<name>/template/` 中的项目遵循以下规则，测试会尽可能检查它们：

- `go.mod.tmpl` 以 `module {{.Module}}` 开头，依赖一个已发布的、包含模板所用全部包的 `github.com/nsgo-dev/game` 版本，并带有 `tool github.com/nsgo-dev/nsgo/cmd/nsgo`。它是唯一含模板动作的文件：`game new` 和 `nsgo init` 也会渲染 `nsgo.yaml`、`main.go` 和其他 `.tmpl` 文件，但 CI 只渲染 `go.mod.tmpl`，模板还必须在工作区中原样构建，所以这些文件渲染后必须与原文相同，`main.go` 中也不能出现 `{{`（例如 `[]T{{...}}` 这样的复合字面量），这类代码放到其他 Go 文件中。其余文件按原样复制，内容不限。名为 `go.mod` 的文件会让该目录成为独立模块，`go:embed` 和工作区都无法包含它。
- `go.sum` 记录所固定模块的校验和。生成方法：在仓库外复制一份模板，把其中的 `go.mod.tmpl` 变成 `go.mod`，然后在那里运行 `GOWORK=off go mod tidy`。
- `game.yaml` 是规范格式（`go run github.com/nsgo-dev/game/cmd/game project check` 会检查），并声明全部六个主要平台的导出预设（`macos_arm64`、`windows_x64`、`linux_x64` 与 `linux_arm64`、面向真机的 `ios`——`ios_simulator` 留在 `dev` 中使用——`android_arm64` 和 `web`）。`nsgo.yaml` 与它一致，且 `build.targets` 仅保留所有操作系统都能构建的跨宿主目标（`windows_x64`、`linux_x64`、`linux_arm64`、`android_arm64`、`web`），使普通 `go tool nsgo build` 在 Linux 和 Windows 上也能直接成功，而 `go tool game release` 构建当前宿主支持的所有预设；`game new` 会替换两者的 `name` 和 `id`。
- 包含 `main.go`、`README.md`、`.gitattributes`、`.gitignore`、`.github/workflows/ci.yml` 和测试，并且在仓库根目录运行 `go run ./cmd/game index template` 无事可做。`.gitattributes` 设置 `* text=auto eol=lf` 使文本文件在不同操作系统下都保持 LF（即使 Windows 版 Git 默认开启 `core.autocrlf=true`），随后将二进制媒体扩展名标记为 `binary`，附带一段注释掉的大型媒体与可锁定源美术 Git LFS 规则，把 `*.scene.yaml` / `*.scene.yml` 指向 `merge=nsgo-scene`，并把场景、预制体和数据表文件路由到 `nsgo-scene` diff 驱动；`.gitignore` 忽略 `.nsgo/`、`.game/` 和 `dist/`；`.github/workflows/ci.yml` 在 Linux、macOS 和 Windows 上运行 `go tool nsgo test ./...`，检查 `game project check`、`game check`、`game index -check`、`game assets -check`（当 `game.yaml` 声明了 `assets` 节时）和 `game replay ./...`（当存在 `*.replay.yaml` 录制文件时），并在 `v*` 标签上用 `game release` 发布 `dist/`（`game new -ci=none` 可省略该工作流）。
- 模板作者编写的每个文件都是文本，与本仓库中的任何项目一样。

缺少上述任何一步时，`internal/gamecli` 的测试都会失败：`_templates/projects` 下的副本与模块的 `template` 目录有任何一个字节不同；某个 `template/*/template` 目录没有注册；某条注册没有副本、模块或 `go.work` 条目；某个模板的 `.gitattributes`、`.gitignore` 或 `.github/workflows/ci.yml` 缺失或不同步（包括 `actionlint` 校验以及验证其中引用的每个 `game` 和 `nsgo` 命令都存在）；本页或其英文版中没有写明模板及其模块的那一行。测试还会用每个模板创建项目，用本地游戏层构建并运行它的测试。

新增模板无需修改 CI：`.github/workflows/ci.yml` 的 `Test (Linux)` 任务列出 `template/template` 和每个 `template/*/template` 目录，并以开发者拿到项目的方式测试每个模板：把模板复制到工作区之外，为 `example.com/<name>game` 渲染 `go.mod`，并在 `GOWORK=off` 下运行 `go tool nsgo test ./...`，因此项目依赖的是 `go.mod.tmpl` 固定的游戏层版本，而不是当前检出的代码。`Test (Windows)` 任务还会在开启 `core.autocrlf=true` 的情况下克隆模板并运行其测试，以验证 `.gitattributes` 的 LF 规则能让规范 YAML 检查持续通过；根模块的测试套件还会运行 `TestTemplateCIWorkflow`（用 `actionlint` 检查每个模板的 `.github/workflows/ci.yml`，Linux 上必须有 `actionlint`）和 `TestGeneratedProjectCIWorkflowRuns`（用 `game new` 生成项目，并实际执行其中的检查与测试步骤），每次改动都在 Linux 和 Windows 上运行，macOS 上则每晚运行（`.github/workflows/nightly.yml`）。如果模板需要尚未发布的包，等该包合入 `main` 后再提升这个固定版本。

## 模板清单

每个模板都在 `game.yaml` 旁边带有一份 `template.yaml`，向提供模板的工具描述它：`game new -list` 打印其中的 `summary`，`game new -list -json` 打印整份清单，编辑器开始界面从中取卡片的本地化标题、简介、维度、类型、方向与输入方式（并提供对应的筛选标签），网站作品展示页的模板条目由 `bun run generate:showcase` 从它生成到 `website/src/content/showcase.templates.generated.ts`（CI 通过 `bun run check:showcase` 校验是否过期），编辑器 MCP 工具 `templates_list` 则按类型、维度、方向、输入方式和玩家数筛选后返回它。该格式由 `pkg/tooling/templatemeta`（`Parse`、`Validate`、`Encode`）读写，其 JSON Schema 发布在 `https://nsgo.games/schemas/template.v1.json`。

| 字段 | 含义 |
| --- | --- |
| `version` | `1` |
| `id` | 模板名称，即 `game new -template` 接受的值 |
| `title`、`summary` | 显示标题和一行简介，以语言代码为键；`en` 必填 |
| `genre` | `action`、`arcade`、`card`、`co-op`、`farming`、`fighting`、`fps`、`idle`、`platformer`、`puzzle`、`racing`、`rhythm`、`roguelike`、`rpg`、`rts`、`shmup`、`starter`、`tower-defense`、`visual-novel` 之一 |
| `dimension` | `2d` 或 `3d` |
| `orientation` | `landscape`、`portrait` 或 `any` |
| `players` | `min` 和 `max`（至少为 1，`max` 不小于 `min`），以及 `local` 和 `online` |
| `inputs` | `keyboard`、`gamepad`、`touch` 和 `mouse` 中的任意几项 |
| `platforms`、`tags` | 自由填写的列表，例如 `[desktop, web, mobile]` |
| `compatiblePacks` | 可选：与该模板创建的项目兼容的库包名称列表，例如 `[cc0-adventurers]` |
| `controls` | 操作说明，以语言代码为键 |
| `cover`、`preview`、`playtest` | 可选：图库封面图、外部托管的悬停预览片段（HTTPS `.mp4` 的 `source`、`sha256`、`size` 及可选 `width`/`height`）和试玩机器人配置 |

清单含有格式未定义的字段、取值不在上述词表中，或缺少 `en` 标题或简介时会被拒绝，并指出字段及其所在行。`Encode` 按上表顺序写出字段，映射的键按顺序排列；模板的 `template.yaml` 与 `Encode` 为它写出的内容不一致，或其 `id` 不是模板名称时，`internal/gamecli` 的测试会失败。清单无法加载或 `id` 与注册名称不一致的模板不会出现在 `game new -list` 和开始界面中，并会被报告，而不会让其他模板一起消失。

## 模板图库媒体

当 `game.yaml` 记录 `origin.kind: template` 时，`game check`、编辑器的问题面板以及编辑器 MCP 的 `game_check` 工具会对字节相同的规则和数据文件、项目名称与窗口标题，以及字节相同的 `README.md` 和 `CREDITS.md` 给出建议性的残留警告。`origin.keep` 可以有意关闭 `rules`、`data`、`name`、`readme` 或 `credits`。来源按 `path` 解析，省略 `path` 时按模块 `source` 解析。若同时填写了两个字段且 `source` 指向内置模板，`path` 必须指向同一个模板。其他来源类型、未知模板和相互冲突的模板标识不会产生残留警告。

模板卡片显示封面图。模板在 `template.yaml` 中用 `cover` 声明它，即模板目录内的一个 PNG，由 `templatemeta.ReadCover` 检查：尺寸为 1280x720（竖屏模板为 720x1280），且不能是空白图。声明的封面缺失、空白或尺寸不对的模板，会像清单损坏的模板一样被 `game new -list` 和开始界面略去并报告。模板还可以在 `template.yaml` 中用 `preview` 声明仓库外编码的静音 `.mp4` 悬停预览片段（HTTPS `source`、64 位小写 `sha256` 摘要、字节数 `size` 以及可选的 `width`/`height`，横屏不超过 864x486、竖屏不超过 486x864），使 Go 模块保持小巧。在编辑器的开始界面上，`editor.ProjectTemplate.Cover` 存放封面的 PNG，绘制在卡片色块上；没有封面的模板仍显示色块。在网站的作品展示页上，`website/src/content/showcase.ts` 中的 `ShowcaseEntry` 可以带一个可选的 `cover` 图片和一个可选的 `preview` 片段，`bun run generate:showcase` 为每个模板条目填入其 `template.yaml` 声明的封面和可选 `preview.source`，并以导入的方式让网站构建一并发布 PNG：封面延迟加载，片段静音并声明为 `preload="none"`，只有在指针停在卡片上或焦点位于卡片内时才会下载和播放，离开后暂停。

封面来自模板自身的确定性运行，而不是手工截图。每个模板的[商店截图计划](shipping.md#商店截图计划) `store/capture.yaml` 都包含一个名为 `gallery`、不带 `scene` 的镜头（模板通过自己的 Go 代码绘制）并给出要截取的帧，以及一个名为 `preview` 的镜头，声明 `frames` 帧范围（`start`、`end` 和可选 `fps`）及不超过 864x486（竖屏 486x864）的尺寸，用于渲染图片序列（`frame-000001.png` 和 `movie.yaml`）以供外部编码预览片段；`template.yaml` 声明 `gallery` 镜头写出的封面图（`store/media/gallery-1280x720.png` 或 `store/media/gallery-720x1280.png`），并在 `CREDITS.md` 中署名。模板的 `gallery_test.go` 只在 `gallery` 构建标签下编译，因此由模板创建的游戏永远不会运行它；它以封面尺寸启动游戏，把固定步推进和 2D 游戏画布（`GalleryGame.Draw`）或通过 `nsgotest.App.GPUReadPixels` 读出的 3D GPU 画面（`GalleryGame.Image`）交给 `capturetest.AssertGalleryCover`，后者通过 `storecapture.Render` 渲染该镜头，并与提交的封面比较。这些镜头遵循图库规则：`gallery` 恰好一个尺寸，1280x720 或 720x1280，只显示游戏本身，不带 HUD、调试叠加层或编辑器界面；`preview` 恰好一个尺寸，横屏不超过 864x486 或竖屏不超过 486x864，从可见游玩画面开始并在开头、中间和结尾校验非空白帧；所有像素同色的空白帧会被拒绝；`frame`、`time` 或 `frames.end` 晚于其输入录像的结束，或晚于本局结束（推进函数返回 `storecapture.ErrRunEnded`，例如游戏结束时），会被拒绝并给出结束时的步数。修改模板外观后，在仓库根目录重新截取封面：

```sh
UPDATE_GOLDEN=1 go tool nsgo test ./template/<name>/template -- -tags gallery -run '^TestGalleryCover$'
```

CI 的模板任务对每个模板不设 `UPDATE_GOLDEN` 运行同一个测试，当游戏画出的画面与封面的差异超过 `capturetest.GalleryTolerance`（像素的 0.1%，用于容纳不同 CPU 架构的浮点差异）时失败，并上传截取结果与差异图。`TestTemplateCoversComeFromTheirCapturePlans` 会在任何模板缺少 `cover`、匹配的 `gallery` 镜头、有效的 `preview` 镜头或 `gallery_test.go` 时失败。

## 模板简报

每个模板都带有规范化的 `brief.yaml`（游戏简报，`project.Brief`），记录简介、类型、平台、美术方向、基调与音频；对于 `playtest.yaml` 从简报取目标的模板，还以手感目标的形式记录这些目标，上下限与 `playtest.yaml` 相同。每项内容都带有 `basis`：`locked` 是只能由人修改的决定，`target` 是要达成的体验目标，`assumption` 是智能体可以调整的默认值。模板把简报标为 `assumption`，把体验目标（包括 `playtest.yaml` 引用的目标）标为 `target`。模板的 `brief.yaml` 缺失、不是规范形式或溯源标记错误，或者 `source: brief.yaml` 的 `playtest.yaml` 目标在简报中找不到对应场景的目标、溯源标记错误或与之不一致时，`internal/gamecli` 的测试都会失败；`playtest.RunTest` 会在 `playtest.report.yaml` 中列出每个简报目标，尚未测量的目标保持 `pending`（[试玩](playtest.md#无头运行与回放)）。

## Credits 与 About

每个模板都在标题菜单、暂停菜单或 HUD 菜单中接入了 `gameui.CreditsOverlay`（`fighting2d` 和 `shmup2d` 同时启用了 `SettingsMenuConfig.About`），玩家可随时查看游戏名称、版本、构建号（`core.App()`）、平台与操作系统版本，一键复制支持信息到剪贴板，并打开可滚动、分页显示的 Credits 界面查看随包打包的资源署名（`resources/credits.yaml`）以及 NSGo 内置的第三方声明（`core.ThirdPartyNotices()`）。每个模板都附带 `credits_test.go` 测试，验证 About、复制与 Credits 界面的打开与关闭流程。

## 在桌面端保护游戏进度

如果关闭窗口会结束进行中的比赛，或丢弃只能手动保存的进度，让游戏报告是否有未保存进度，用 `gameui.GuardQuit` 处理关闭请求，再显示 `gameui.QuitConfirmation`。比赛无法保存时，请说明玩家即将离开比赛，并省略对话框的 `Save` 回调。自动保存的游戏可让适配器先完成保存。适配器也会处理系统强制退出。[退出时保护未保存进度](loop.md#退出时保护未保存进度)。

Hollowbrook（RPG）会在丢弃上次保存后的进度前询问玩家。「保存并退出」和进入后台时写入的检查点都使用「读取游戏」里的「自动存档」栏位，与手动存档分开。RTS 和 FPS 模板在等待玩家确认期间暂停未结束的比赛，比赛结束后可以直接关闭。
