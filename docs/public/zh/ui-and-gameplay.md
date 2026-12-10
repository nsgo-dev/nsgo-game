---
title: 界面与玩法
description: 选择界面类型，运行事件和对话，再加入所属类型的规则。
group: 界面与玩法
order: 58
---

界面有两种，一个游戏可以同时使用：

| 使用 | 适用于 |
| --- | --- |
| 原生 NSGo 视图 | 暂停菜单、设置、输入框，以及需要屏幕阅读器朗读的内容 |
| [gameui](gameui.md) | 与游戏画面同风格的 HUD 和菜单，可用手柄操作 |

## 让事情随时间发生

在游戏时钟上安排事件，游戏暂停时它们也会停下：

```go
var timers flow.Timers

spawner := timers.Every(500*time.Millisecond, spawnWave)

// 在 Update 中：
timers.Update(dt)
```

用 `spawner.Cancel()` 取消。[flow](flow.md) 还提供序列、状态机和事件总线，[dialogue](dialogue.md) 用来运行对话。

## 加入所属类型的规则

只导入游戏需要的包；[游戏类型](genres.md)按类型列出了它们。数据都写在 YAML 文件中，修改道具、任务或波次不需要改代码。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [gameui](gameui.md) | 画布内的 HUD、菜单和设置界面，支持主题、布局和手柄焦点。 |
| [flow](flow.md) | 随游戏暂停的计时器、序列、状态机、事件总线和命令列表。 |
| [dialogue](dialogue.md) | 运行带选项、变量和存档的 Yarn Spinner 脚本。 |
| [vn](vn.md) | 呈现带立绘、背景、回看、快进和自动播放的视觉小说。 |
| [表达式](expr.md) | 计算写在 YAML 文件中的条件和公式。 |
| [Gameplay 标签](tags.md) | 用层级化的玩法标签命名状态和类别。 |
| [stats](stats.md) | 属性、修正值、限时效果、叠加和免疫。 |
| [ability](ability.md) | 带消耗、冷却、选取目标、充能和连段的技能。 |
| [cues](cues.md) | 用粒子、声音和震动响应玩法事件。 |
| [inventory](inventory.md) | 道具目录、背包、网格、装备和重量。 |
| [物品栏制作](inventory-crafting.md) | 一步完成材料到产物的交换，不会只完成一半。 |
| [quest](quest.md) | 带目标、前置条件、分支和奖励的任务。 |
| [loot](loot.md) | 带保底、必出和嵌套的权重掉落表。 |
| [rpgdata](rpgdata.md) | 用 YAML 文件描述职业、敌人、技能、状态和公式。 |
| [关卡进度](progression.md) | 带解锁规则、星级和玩家进度的关卡包。 |
| [生成导演](spawn.md) | 安排波次和无尽刷怪，同一种子可完整重现。 |
| [建造网格](placement.md) | 按足迹和规则在方形、六边形或等距网格上放置建筑。 |
| [rooms](rooms.md) | 连接房间，在房间之间移动相机，并记住房间状态。 |
| [worldmap](worldmap.md) | 显示已探索的房间、小地图和标记。 |
| [fog](fog.md) | 为每个队伍隐藏和揭开网格。 |
| [游戏时间](gametime.md) | 游戏日历、日程和昼夜变化。 |
| [undo](undo.md) | 在解谜和策略游戏中撤销和重做操作。 |
| [battle](battle.md) | 用 RPG 数据运行回合制和计时制战斗。 |
| [cards](cards.md) | 支持拖放、手牌、牌组和规则的卡牌桌面。 |
| [bullets](bullets.md) | 用 YAML 编写射击游戏的弹幕。 |
| [fighting](fighting.md) | 格斗游戏的搓招、连段、输入历史和回合。 |
| [framedata](framedata.md) | 用帧描述招式，包含攻击框、受击框和推挤框。 |
| [rts](rts.md) | 用流场和阵型选择、编组并移动大量单位。 |
| [rhythm](rhythm.md) | 谱面、跟随音乐的时钟、判定窗口和校准。 |
| [idle](idle.md) | 大数、生成器、升级、离线收益和转生。 |
| [农场规则](farming.md) | 季节，以及浇水后生长的作物。 |
| [三消棋盘](match3.md) | 带特殊棋子、障碍、提示和可回放步骤的三消棋盘。 |
| [三消关卡](match3-levels.md) | 用 YAML 编写三消关卡、目标和障碍。 |
| [合并游戏](mergegame.md) | 带合成链、生成器、订单和体力的合成棋盘。 |
