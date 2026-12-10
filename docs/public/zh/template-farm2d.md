---
title: Farm2D 模板
description: 带日历、作物和村民的农场游戏。
group: 项目模板
order: 180
---

蓟花农场（`farm2d`）是俯视视角的农场与生活模拟。玩家开垦田地、播种、浇水，然后睡觉结束一天；作物每浇水一天长一个阶段，成熟后用镰刀收割并放进出货箱，卖得的钱在夜里结算。商店按营业时间开门，村民按每天的日程行动并每天收一份礼物，工作台可以制作两个配方。

用 `game new -template farm2d mygame` 从它创建项目，然后用 `go tool nsgo dev` 运行，用 `go tool nsgo test ./...` 测试。

## 展示内容

- 用 `gametime.Clock` 实现昼夜时钟：游戏内一小时持续 `secondsPerHour` 秒现实时间，每天从 `wakeHour` 开始，到 `passOutHour` 仍未睡觉的玩家会晕倒，第二天早上在床上醒来。傍晚时农场逐渐变暗。
- 用 `farming.Crop` 实现作物：`data/crops.yaml` 中的每种作物每浇水一天长一个阶段，成熟后一直保持到收割，进入它不生长的季节时枯萎。
- 对面前的格子使用工具：锄头开垦土地，水壶浇水并在池塘装满，种子用来播种，镰刀收割成熟作物并清除枯萎作物。床、出货箱、工作台和商店柜台也用同样的方式使用。
- 用 `inventory` 实现背包和配方：`data/items.yaml` 保存工具、带 `price` 的种子、带 `sell` 售价的作物和菜肴，以及水壶的 `capacity`；工作台用 `inventory.Craft` 执行 `data/recipes.yaml` 中的配方。
- `data/schedules.yaml` 中的村民：每个村民走向日程中最近一站的格子，店主的商店只在营业时间内开门，村民最爱和喜欢的礼物增加的好感度不同。
- 夜晚：出货箱结算，浇过水的作物生长，日期前进，收入界面列出卖出的物品。
- 每天早上通过 `save.Store` 存档。当前版本读不了的存档（例如来自更新版本的存档）会被保留，本次游玩不会覆盖它。
- 一份输入映射同时支持键盘、手柄和触屏：`controls.touch.yaml` 通过 `input.TouchControls` 提供浮动摇杆和 A、B 按钮，轻触玩家相邻的格子会对它使用手中的物品，快捷栏的格子用来切换物品。

## 场景与数据文件

| 文件 | 内容 |
| --- | --- |
| `scenes/farm.scene.yaml` | 自动加载的主[场景](scene.md)，由编辑器打开：`terrain` 图块层（`tilesets/farm.tileset.yaml`）以及放置 `start`、`bed`、`bin`、`workbench` 和 `counter` 对象的 `actors` 层。 |
| `tilesets/farm.tileset.yaml`、`tilesets/farm.png` | YAML [图块集](tilemap.md)及其图片（草地、小路、可开垦土壤、地板、栅栏、墙壁、池塘、树与设施）。 |
| `data/calendar.yaml` | `secondsPerHour`、`wakeHour`、`passOutHour`、`daysPerSeason` 和 `seasons`，每个季节有 `id` 和 `name`。 |
| `data/crops.yaml` | 每种作物的 `seed` 和 `produce` 物品、`stages`（第一阶段是种子，最后阶段成熟）、`daysPerStage` 以及生长的 `seasons`。 |
| `data/items.yaml` | 物品目录。 |
| `data/recipes.yaml` | 每个配方的 `inputs` 和 `outputs`，写成 `{item, count}` 列表。 |
| `data/schedules.yaml` | 每个村民的 `schedule`（由 `at` 时间 `"HH:MM"` 和 `cell` 组成），可选的 `shop`（`opens`、`closes` 和 `sells`），以及可选的 `gifts`（`loved` 和 `liked` 物品）。 |

每个文件都有 `version` 字段并拒绝未知字段，测试会检查农场场景、图块集和数据文件能否加载、彼此一致、通过 `game check`，并保持规范格式。日程中的各站必须按时间排序并位于可行走的格子上。

## 测试

通关测试会开垦、播种并给一棵芜菁浇水，睡到它成熟后收割、出货并查看收入，分别用键盘、手柄以及触屏按钮和轻触各玩一遍。规则测试检查作物只在浇过水的日子生长并在季节结束时枯萎、村民在指定时间位于日程所说的位置，以及商店营业时间、夜间结算、送礼、晕倒和每天早上的存档。

## 尚未包含

农场和小镇广场目前共用一个场景，而非拆分成两个独立场景。箱子、工具耐久和物品品质，放置栅栏、洒水器和建筑，以及通过 `flow` 和 Yarn 的对话，目前都还不在模板中。
