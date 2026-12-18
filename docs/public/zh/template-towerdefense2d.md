---
title: 塔防模板
description: 建造和升级防御塔，抵挡一波波敌人。
group: 项目模板
order: 172
---

`towerdefense2d` [模板](templates.md)是 Bramble Gate，一个小型 2D 塔防游戏：敌人沿着道路从出生点走向城门，玩家在道路旁的草地上建造防御塔，用敌人掉落的金钱升级，并在准备好时召唤每一波敌人。挡住全部五波即为胜利；让价值十条生命的敌人穿过城门即为失败。它可在桌面、移动端和 Web 上用键盘、手柄或触摸操作，所有美术都由代码绘制。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template towerdefense2d mygame
cd mygame
go tool nsgo dev
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/towerdefense2d -module example.com/mygame mygame` 会写出同样的项目。

## 它展示了什么

- 关卡地图是一个[场景文件](scene.md)（`scenes/level1.scene.yaml`），使用 YAML [图块集](tilemap.md)（`tilesets/ground.tileset.yaml` 指向 `tilesets/ground.png`）绘制，并放置 `spawn` 和 `gate` 对象供编辑器直接打开与编辑；波次数值（`data/level.yaml`）、防御塔（`data/towers.yaml`）、投射物（`data/projectiles.yaml`）和防御塔足迹（`data/footprints.yaml`）与场景一起由 `game.yaml` [自动加载](project.md)，并在启动时互相校验。
- 道路是在场景的道路格上用 `pathfind.AStar`（[pathfind](pathfind.md)）找到的最短路径；地图是一个 [tilemap](tilemap.md)，每个格子被标记为道路、可建造或实心，并通过 `placement/tileterrain` 接入[建造网格](placement.md)完成足迹校验、占用记录与虚影预览。
- 防御塔和敌人的数值保存在 [stats](stats.md) 属性表上：升级是永久的属性效果，冰霜塔的减速是作用在敌人速度上的定时修饰符。
- 防御塔向沿道路走得最远的敌人发射 [bullets](bullets.md) 弹幕模式，并按投射物的飞行时间提前瞄准；迫击炮的命中会溅射，冰霜弹会减速。
- 固定步长[循环](loop.md)以每秒 60 步运行世界，最快速度下每次更新最多三步；[screen](screen.md) 视口把 480×320 的地图适配到任意窗口，上面是原生 HUD，并在手机上请求横屏方向（`cx.RequestOrientation(core.OrientationLandscape)`）。
- `game.yaml` 中的[输入](input.md)映射给每个动作绑定按键，除数字键选塔和中途重开外也都绑定了手柄按钮，并把光标绑定到方向键、十字键和左摇杆；点按战场移动光标，再点一次即建造。
- 无头 `nsgotest` 通关测试分别用键盘、手柄和触摸，按一套方案打到胜利，按另一套打到失败。

## 如何组织

| 文件 | 内容 |
| --- | --- |
| `game.yaml` | 项目文件：窗口、虚拟分辨率、输入映射、自动加载的主场景和数据文件、导出预设。 |
| `scenes/level1.scene.yaml` | 编辑器打开的关卡场景：`terrain` 图块层（`tilesets/ground.tileset.yaml`）以及放置 `spawn` 和 `gate` 对象的 `actors` 层。 |
| `tilesets/ground.tileset.yaml`、`tilesets/ground.png` | YAML 图块集及其图片（可建造草地、道路、出生点、城门、岩石和水）。 |
| `data/level.yaml` | 初始金钱和生命、敌人种类和波次。 |
| `data/towers.yaml` | 防御塔种类：造价、颜色、属性、升级、各自发射的弹幕模式，以及出售时退还的比例。 |
| `data/projectiles.yaml` | 投射物，一个 [bullets](bullets.md) 弹幕模式文件。 |
| `data/footprints.yaml` | 防御塔足迹与可建造地形规则，一个[建造网格](placement.md)文档。 |
| `data.go` | 关卡数值和防御塔格式、`applyLevelScene`、校验，以及 `LoadData`。 |
| `world.go` | 模拟：道路、出生、行走、索敌、命中、金钱、生命和胜负。 |
| `game.go` | 控制器：循环、输入动作、光标和 HUD 状态。 |
| `view.go` | 状态栏、战场画布、工具栏和结束横幅，以及战场的绘制。 |
| `art.go` | 用代码绘制的投射物。 |
| `*_test.go` | 场景、格式、模拟和通关测试。 |

`World` 没有自己的时钟或随机数：相同的调用得到相同的游戏，所以它的测试直接驱动它，而通关测试通过 `nsgotest` 驱动整个应用。

## 场景与数据文件

`scenes/level1.scene.yaml` 是 `game.yaml` 自动加载的主场景。其 `terrain` 层使用 `tilesets/ground.tileset.yaml` 中的图块（`buildable: true` 草地可建塔，`road: true` 为敌人行走道路，`solid: true` 为岩石和水），`actors` 层按对象的 `kind` 属性放置标记：

| 种类（`kind`） | 含义 |
| --- | --- |
| `spawn` | 敌人进入的道路格；恰好一个 |
| `gate` | 敌人离开的道路格；恰好一个 |

必须有道路连接出生点和城门。`data/level.yaml`（第 2 版）和 `data/towers.yaml`（第 1 版）是模板自己的格式，拒绝未知字段并保持确定性往返，由 `TestDataFilesAreCanonical` 和 `TestLevelSceneIsCanonical` 检查。敌人有 `health`、`speed` 和可选的 `armor` 属性、击败奖励 `reward`，以及漏过时损失的生命 `leak`。一波由并排出生的若干组组成，每组在 `delay` 之后每隔 `interval` 出生一个敌人，共 `count` 个；清完一波后支付 `bonus`。

防御塔需要 `damage`、`range`（游戏点）和 `cooldown`（秒）属性；`splash` 会伤害命中点该半径内的所有敌人，`slow` 加上 `chill` 会在若干秒内削减被命中敌人一定比例的速度。升级由 `cost` 和按 [stats](stats.md) 写法给出的属性 `modifiers` 组成。防御塔的 `pattern` 指向 `data/projectiles.yaml` 中只发射一次的弹幕模式。

## 在哪里修改

- 在编辑器中打开 `scenes/level1.scene.yaml` 绘制图块或移动 `spawn`、`gate` 对象；在 `data/level.yaml` 中添加敌人、波次或调整经济。地图以游戏点计的尺寸必须等于 `game.yaml` 中 `display` 的 `width` 和 `height`，所以两处要一起改；尺寸不一致时 `LoadData` 会拒绝加载。
- 在 `data/towers.yaml` 中添加防御塔种类或升级，并在 `data/projectiles.yaml` 中添加它的投射物；HUD 会列出每一种，数字键选择前三种。
- 在 `world.go` 的 `World.fire` 或 `World.hit` 中读取新属性，给防御塔新的行为。
- 用 `sprite.LoadAtlas` 和图片文件替换 `art.go` 中绘制的美术。
- 在 `game.yaml` 的 `input` 部分重新绑定操作。

修改之后，`go tool nsgo test ./...` 会显示文件是否仍能加载、`plan_test.go` 中的 `winningPlan` 是否仍能获胜；修改数据文件后，用 `go run github.com/nsgo-dev/nsgo-game/cmd/game index` 更新 `game.index.yaml`。
