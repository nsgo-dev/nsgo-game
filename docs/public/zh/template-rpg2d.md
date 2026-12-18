---
title: rpg2d 模板
description: 带对话、任务和背包的俯视角 RPG。
group: 项目模板
order: 181
---

`rpg2d` 是一个名叫 Hollowbrook 的小型俯视角 RPG：一座小镇和镇门外的草地、三个可以交谈的人物、装着物品与装备的背包、一个任务、回合制战斗和三个存档槽。它是[模板](templates.md)之一，也是这类游戏的起点。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template rpg2d mygame
cd mygame
go tool nsgo dev
go tool game playtest
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/rpg2d -module example.com/mygame mygame` 会写出同样的项目。

## 它展示了什么

Hollowbrook 神龛里的灯熄灭了。治疗师 Mira 需要从 Whisper Meadow 采来三朵发光菇（glowcap）才能把它重新点亮，而一头名叫 Thornhide 的老荆棘野猪让采集的人不敢靠近。起始的木棍打不过 Thornhide：玩家要从苔藓史莱姆身上赚够买 Bram 铁剑的金币，在草地里找到皮背心，装备好两者，赶走 Thornhide，再把发光菇带回去就能获胜。战斗中 HP 耗尽则游戏结束，可以读取存档或开始新游戏。

| 类型要素 | 模板的做法 | 包 |
| --- | --- | --- |
| 地图 | 编辑器可打开的两个场景文件，各有一个用 YAML 图块集绘制的图块层（实心图块阻挡行走），人物、敌人、物品和出口作为对象摆放；镜头跟随玩家 | [tilemap](tilemap.md)、[场景](scene.md) |
| 行走 | 固定步长循环上逐格移动，地图之间的出口，走上去即可拾取的物品，以及巡逻的敌人 | [loop](loop.md) |
| 对话 | Yarn Spinner 脚本：带分支选项、根据玩家所持物品的条件，以及给予和收回物品、开始任务、治疗的命令，配合立绘和打字机效果播放 | [vn](vn.md)、[dialogue](dialogue.md) |
| 物品与装备 | 由格子组成的背包，以及武器、护甲和护符槽，其加成来自具名效果 | [inventory](inventory.md)、[stats](stats.md) |
| 任务 | 一个任务，目标为采集、击败和回报，完成时发放奖励 | [quest](quest.md) |
| 战斗 | 回合制战斗，可以攻击、喝药和逃跑，首领战无法逃跑 | [battle](battle.md) |
| 存档 | 应用存储中的三个槽位，保存背包、装备、任务、对话状态和所在地图 | [save](save.md) |
| 画面 | 标题、地图、战斗、失败和胜利场景，之间以淡入淡出切换 | [scene](scene.md) |

键盘和手柄操作绑定在 `game.yaml` 的输入映射里：键盘上的方向键、WASD、Enter、Escape 和 Tab，手柄上的十字键、左摇杆、South、East 和 Start。屏幕触控控件由 `input.TouchControls` 从 `controls.touch.yaml` 读取：左下角驱动 `moveX`/`moveY` 的浮动摇杆，以及右下角的 A（确认）和 B（取消）按钮，以视图坐标布局在安全区内。它们在手机和平板上一开始就显示，在桌面上默认隐藏直到屏幕被触摸，再次使用键盘或手柄时会重新隐藏。菜单是原生按钮，点一下即可选中条目，键盘和手柄则移动其上的选中框。根作用域为 480×270 的虚拟分辨率在手机上请求横屏方向（`cx.RequestOrientation(core.OrientationLandscape)`）。

测试通过应用完整地玩这个游戏：用键盘玩到胜利画面，用手柄和屏幕触控控件玩到失败画面，途中还会存档和读档。

## 存档与启动错误

无法读取的槽位或由更新版本游戏写入的槽位不会被覆盖，用于后台和退出检查点的自动存档也受到同样保护。保存或读取失败时，提示会指出是哪个存档槽以及下一步怎么做：存储空间已满时腾出空间，存档损坏时改用其他存档槽，存档来自更新版本时更新游戏，其他情况则重试。读取最新副本已损坏的存档槽时会从备份恢复，并说明最近的部分进度可能丢失。**详情**显示存档槽、`core.App()` 报告的版本和构建号以及原始错误，可通过**复制详情**附在问题反馈里；标题从不显示原始错误。

数据文件加载失败时，窗口会以启动错误画面代替游戏：用一句话说明失败原因，显示版本和构建号，提供带**复制详情**的**详情**以及**重试**。开发构建会直接展开详情，在 `go tool nsgo dev` 下编辑数据文件时可以立即看到要修正的地方。提示和画面在中文设备上显示中文，其他情况显示英文，文本位于 `strings/`。

## 它的组织方式

| 文件 | 内容 |
| --- | --- |
| `game.yaml` | 项目文件：窗口、480×270 的虚拟分辨率、输入映射和导出预设 |
| `controls.touch.yaml` | 屏幕触控布局：驱动 `moveX`/`moveY` 的浮动摇杆以及 A、B 按钮，由 `input.TouchControls` 读取 |
| `scenes/town.scene.yaml`、`scenes/field.scene.yaml` | 地图，每张一个场景：一个 `terrain` 图块层，以及一个 `actors` 对象层，每个对象的 `kind` 属性说明它是什么（见下文） |
| `tilesets/overworld.tileset.yaml`、`tilesets/overworld.png` | 地图图块：`solid` 图块阻挡行走的 YAML 图块集，以及它的图片 |
| `data/world.yaml` | 敌人种类及其图片和头目标记，以及每张地图的场景文件。格式定义在 `world.go` 中：带版本号，拒绝未知字段，读入再写回不会有任何改变 |
| `data/rpg.yaml` | 主角职业与角色，以及每种敌人的显示名称、生命、攻击、防御和金币奖励，由 [`rpgdata`](rpgdata.md) 读取 |
| `data/items.yaml`、`data/stats.yaml`、`data/quests.yaml` | 物品目录、玩家属性与装备效果，以及任务书 |
| `data/cast.yaml`、`data/dialogue.yarn` | 人物的名字、颜色和立绘，以及他们说的话 |
| `data.go` | 读入数据文件并检查它们彼此一致：它们提到的每个物品、敌人、人物、对话节点、效果和图片都存在 |
| `game.go`、`menu.go`、`save.go` | 规则、菜单和存档槽，不涉及绘制和输入设备，测试可以直接驱动 |
| `input.go`、`draw.go`、`art.go`、`ui.go` | 把输入映射读成一步的意图、各画面的绘制、启动时绘出的角色与头像，以及带 HUD 的应用 |
| `notice.go`、`strings/` | 存档提示和启动错误画面，以及它们的英文和中文文本 |
| `playtest.yaml`、`playtest_test.go` | [`topdown-explorer`](playtest.md) 自动化试玩配置与由 `go tool game playtest` 驱动的 `TestPlaytest` 适配器 |

## 在哪里修改

编辑器会打开 `town` 自动加载主场景 `scenes/town.scene.yaml`，`scenes/field.scene.yaml` 可从文件列表打开。在 `terrain` 层上绘制图块，在 `actors` 层上移动对象；游戏运行的就是场景里的内容。每个对象位于其坐标所在的格子，并带有 `kind` 属性：

| `kind` | 含义 | 其他属性 |
| --- | --- | --- |
| `start` | 新游戏的起点，整个世界恰好一个 | |
| `entry` | 从其他地图的出口到达的位置 | |
| `exit` | 把玩家带到另一张地图 | `map`，`data/world.yaml` 中的地图 ID；`entry`，那张地图上入口对象的 ID |
| `person` | 可以交谈的人物；对象 ID 即其在 `data/cast.yaml` 中的名字 | `art`，人物图片；`node`，`data/dialogue.yarn` 中的节点 |
| `foe` | 遇到时开始战斗的敌人 | `foe`，`data/world.yaml` 的 `foes` 中的一个种类 |
| `waypoint` | 敌人巡逻路线上的一站；敌人按场景中列出的顺序走向各站，再走回原处 | `patrol`，敌人对象的 ID |
| `item` | 走上去即可拾取的物品 | `item`，`data/items.yaml` 中的物品；`count`，可选，至少为 1 |
| `bench` | 主角和镇民休息的长椅 | |

游戏会拒绝违反规则的地图：继承其他场景的场景、带子对象或实例化场景的对象、对象在地图外或在实心图块上、两个人物在同一格、出口通往不存在的地图或入口、巡逻路线穿过实心图块、人物或静止的敌人，以及在各地图间重复使用的人物、敌人或物品 ID。

- **地图**：新建一个场景，带一个基于 `tilesets/overworld.tileset.yaml` 的 `terrain` 图块层，在 `data/world.yaml` 的 `maps` 中列出它，并在另一张地图上加一个通往它某个入口对象的出口对象。新的图块种类放进图块集，图片画进 `tilesets/overworld.png`；新的敌人种类放进 `data/world.yaml` 的 `foes`，图片写进 `art.go`。
- **人物**：在某张地图场景中加一个 `person` 对象，在 `data/cast.yaml` 中加上其立绘，并在 `data/dialogue.yarn` 中给他一个节点。
- **物品**：加到 `data/items.yaml`。装备还需要在 `data/stats.yaml` 中有一个同名效果。
- **任务**：加到 `data/quests.yaml`，并在对话中用 `<<start id>>` 开始它。`data.go` 中的 `mainQuest` 是完成即获胜的任务。
- **平衡**：敌人的属性在 `data/rpg.yaml` 中，玩家的在 `data/stats.yaml` 中。`TestThornhideNeedsTheIronSword` 检查整个游戏围绕的那场战斗。
- **操作**：键盘和手柄编辑 `game.yaml` 中的输入映射，屏幕触控控件编辑 `controls.touch.yaml`。
- **美术**：替换 `tilesets/overworld.png` 来更换图块，把 `art.go` 中的 `newAtlas` 换成 `sprite.LoadAtlas` 来更换角色，保留场景和数据文件使用的帧名。新增的图片都要写进 `CREDITS.md`。
