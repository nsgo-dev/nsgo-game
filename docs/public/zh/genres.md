---
title: 游戏类型
description: 按游戏类型找到最接近的模板、包和示例。
group: 快速开始
order: 14
---

从最接近目标游戏的模板开始，再组合下列包。模板是完整、经过测试的项目，示例展示相同系统在运行中的样子。没有专用模板的类型代表贡献机会，不代表引擎内置了完整套件。

## 平台跳跃与银河恶魔城

从 [platformer2d](template-platformer2d.md) 或 [Cave Run](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/caverun) 开始。[`platformer`](platformer.md) 提供土狼时间和蹬墙跳，[`rooms`](rooms.md) 处理房间切换，[`worldmap`](worldmap.md) 管理发现，[`save`](save.md) 保存检查点，[`undo`](undo.md) 支持可逆地图操作。银河恶魔城从 [metroidvania2d](template-metroidvania2d.md) 开始：两个区域里的能力门、二段跳和冲刺、存档点与世界地图；战斗仍需游戏自己实现。

## 俯视角 RPG

从 [rpg2d](template-rpg2d.md) 开始。组合 [`scene`](scene.md)、[`dialogue`](dialogue.md)、[`inventory`](inventory.md)、[`quest`](quest.md)、[`fighting`](fighting.md)、[`save`](save.md) 和 [`l10n`](l10n.md)。模板只提供起始切片，队伍、商店和更多内容属于游戏代码。

## Roguelike

从 [roguelike2d](template-roguelike2d.md) 开始。[`procgen`](procgen.md) 生成带种子的房间和洞穴，[`loot`](loot.md) 处理掉落，[`stats`](stats.md) 应用修饰，[`ability`](ability.md) 管理冷却，[`replay`](replay.md) 让运行可重现。遭遇、元进度和运行规则由项目决定。

## 射击与弹幕

从 [shmup2d](template-shmup2d.md) 或 [Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst) 开始。[`bullets`](bullets.md)、[`particles`](particles.md)、[`pixelfx`](pixelfx.md)、[`ai`](ai.md) 和 [`replay`](replay.md) 覆盖弹道、特效、敌人和确定性测试。多人、制作工具和大量关卡仍需自己实现。

## Survivors-like

从 [survivors2d](template-survivors2d.md) 开始，并以 [Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst) 作为小型竞技场参考。[`spawn`](spawn.md) 控制敌群节奏，[`loot`](loot.md) 负责升级抽选，[`spatial`](spatial.md)、[`mempool`](mempool.md) 和 [`entities`](entities.md) 让 1500 个敌人在手机的一帧内完成更新，[`bullets`](bullets.md) 负责武器弹幕。角色构筑和元进度属于项目设计，可以再组合 [`stats`](stats.md)、[`ability`](ability.md) 和 [`save`](save.md)。

## 塔防

从 [towerdefense2d](template-towerdefense2d.md) 开始。使用 [`pathfind`](pathfind.md)、[`rts`](rts.md)、[`bullets`](bullets.md)、[`stats`](stats.md) 和 [`procgen`](procgen.md) 处理路线、波次、攻击和地图。模板没有任意塔目录或多人编辑工具。

## RTS

从 [rts2d](template-rts2d.md) 开始。[`rts`](rts.md) 提供流场、群组、编队和控制组，[`fog`](fog.md)、[`pathfind`](pathfind.md)、[`worldmap`](worldmap.md) 和 [`save`](save.md) 处理视野、导航、地图和持久化。联网和经济模拟仍需自己实现。

## 益智与消除

从 [puzzle2d](template-puzzle2d.md)、[match3](template-match3.md) 或 [Slide Gem](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem) 开始。组合 [`undo`](undo.md)、[`tween`](tween.md)、[`input`](input.md)、[`gameui`](gameui.md)、[`save`](save.md) 和 [`datatable`](datatable.md)。三消游戏用 [`match3`](match3.md) 处理棋盘规则、特殊宝石、障碍、目标和求解机器人，关卡采用它的[关卡格式](match3-levels.md)，[`progression`](progression.md) 负责关卡包、星级和解锁。合并游戏从 [merge2d](template-merge2d.md) 开始：[`mergegame`](mergegame.md) 提供合成链、生成器、订单和棋盘，[`idle`](idle.md) 提供关闭期间照样恢复的体力和充能。物理解谜游戏从 [physics2d](template-physics2d.md) 开始：[`physics`](physics2d-rigid.md) 提供刚体、可断开的关节和接触事件，[`playtest`](playtest.md) 的解谜机器人检查每关都能过关。

## 卡牌与构筑

从 [cards2d](template-cards2d.md) 开始。[`cards`](cards.md) 负责卡牌布局和拖拽，[`random`](determinism.md#2-按用途使用带种子的-randomstream) 提供确定性发牌，[`stats`](stats.md) 与 [`ability`](ability.md) 表达效果，[`save`](save.md) 保存运行。规则、牌组经济和对手逻辑在游戏中实现。

## 放置

从 [idle](template-idle.md) 开始。组合 [`stats`](stats.md)、[`save`](save.md)、[`l10n`](l10n.md) 和 [`gameui`](gameui.md)。模板展示离线进度和转生，平衡、云同步和变现不内置。

## 合成、农场与生活模拟

农场与生活模拟从 [farm2d](template-farm2d.md) 开始：用 [`gametime`](gametime.md) 实现带季节的昼夜时钟，用 [`farming`](farming.md) 实现作物，用 [`inventory`](inventory.md) 管理工具、种子和配方，另有村民日程和每天早上的存档。合成游戏目前没有专用模板。组合 [`datatable`](datatable.md)、[`dialogue`](dialogue.md)、[`inventory`](inventory.md)、[`quest`](quest.md)、[`worldmap`](worldmap.md)、[`save`](save.md) 和 [`gameui`](gameui.md)，俯视视角可从 [rpg2d](template-rpg2d.md) 开始。

## 生存与制作

目前没有专用模板。可从 [rpg2d](template-rpg2d.md) 开始，组合 [`inventory`](inventory.md)、[`stats`](stats.md)、[`procgen`](procgen.md)、[`loot`](loot.md)、[`worldmap`](worldmap.md) 和 [`save`](save.md)。配方、采集和持久化策略由项目决定。

## 城市建造

目前没有专用模板。[`rts`](rts.md)、[`worldmap`](worldmap.md)、[`pathfind`](pathfind.md)、[`datatable`](datatable.md)、[`fog`](fog.md) 和 [`undo`](undo.md) 提供有用部件。建造规则、分区和模拟调度需要项目架构。

## 赛车

从 [racing3d](template-racing3d.md) 开始。[`vehicle3d`](vehicle3d.md) 提供射线车辆和幽灵圈，[`physics3d`](physics3d.md) 提供碰撞，[`scene3d`](scene3d.md) 提供相机和场景对象。赛道制作、对手和在线比赛仍需自己实现。

## 格斗

从 [fighting2d](template-fighting2d.md) 开始。[`fighting`](fighting.md) 识别动作和连段，[`framedata`](framedata.md) 处理判定框和帧数据，[`replay`](replay.md) 支持确定性输入。该模板只支持本地对战；[versus2d](template-versus2d.md) 通过 [`netplay`](netplay.md) 以回滚网络同步进行在线一对一对战。两者都没有角色编辑器。

## 音游

从 [rhythm](template-rhythm.md) 开始。[`rhythm`](rhythm.md) 用音频时钟保持谱面，[`input`](input.md) 读取轨道，[`save`](save.md) 保存通关，[`l10n`](l10n.md) 本地化界面。谱面制作、授权和在线排行榜属于项目工作。

## 视觉小说

从 [visualnovel](template-visualnovel.md) 或 [Observatory](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/observatory) 开始。组合 [`vn`](vn.md)、[`dialogue`](dialogue.md)、[`l10n`](l10n.md)、[`save`](save.md) 和 [`gameui`](gameui.md)。肖像和配音管线取决于项目资产与内容工具。

## 本地派对游戏

从 [coop2d](template-coop2d.md) 或 [fighting2d](template-fighting2d.md) 开始。[`input`](input.md) 与 [`gameui`](gameui.md) 处理共享控制和菜单，[`rts`](rts.md) 处理选择和编组，[`save`](save.md) 保存本地进度。[versus2d](template-versus2d.md) 演示了基于 [`netplay`](netplay.md) 的在线房间、邀请链接和中继；不包含匹配。

## 超休闲

从 [starter](templates.md) 或触控优先的 [Slide Gem](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem) 开始。[`input`](input.md)、[`gameui`](gameui.md)、[`tween`](tween.md)、[`save`](save.md) 和 [`screen`](screen.md) 覆盖手势、反馈、菜单、持久化和手机布局。单触无尽游戏从 [tap2d](template-tap2d.md) 开始。带在线榜单的冲分玩法从 [league2d](template-league2d.md) 开始，它加上了游客[账号](accounts.md)和[自托管排行榜](leaderboard-selfhost.md)。

## 应用中的游戏

当游戏只是一个更大应用（例如品牌、学习或工具类应用）中的一页时，从 [shell2d](template-shell2d.md) 开始。NSGo 的 `base.Nav` 和 `ui` 控件构成应用的页面，游戏在其中一个路由上用 [`gameloop.Loop`](loop.md) 运行，被推入的页面覆盖时暂停。[`save`](save.md) 只保留一个设置存储，由应用的设置页写入，游戏的 [`sound`](sound.md) 混音器、[`input`](input.md) 动作和 [`a11y`](a11y.md) 辅助功能读取。

## 下一步

完整模板列表见[模板](templates.md)，项目设置和协作流程见[开始使用](getting-started.md)与[开始使用](getting-started.md)。上面的每个包链接都会进入对应的 API 和格式指南。
