---
title: roguelike2d 模板
description: 带随机楼层的回合制地牢游戏。
group: 项目模板
order: 182
---

`roguelike2d` 是一个小型回合制 roguelike：探索者下到微光深渊（Glimmerdeep）的五层，与栖居其中的怪物战斗，收集武器、护甲、药水、药剂和碎晶，最后从底层（`scenes/vault.scene.yaml`）取走心之余烬（Heart Ember），而宝库守卫（Vault Warden）就站在它上面。第 1 至 4 层由本局种子程序化生成，第 5 层是编辑器可直接打开的手工场景文件，且每一层都共用同一份 YAML 图块集（`tilesets/dungeon.tileset.yaml`）绘制。死亡是永久的：一局结束的那一刻，这一局的存档就被删除，同时保留本局总结和所有对局的记录。它基于 [`procgen`](procgen.md)、[`entities`](entities.md)、[`loot`](loot.md)、[`stats`](stats.md)、[`ability`](ability.md)、[`save`](save.md)、`random`、[`input`](input.md)、[`tilemap`](tilemap.md) 和 [`screen`](screen.md) 构建。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template roguelike2d mygame
cd mygame
go tool nsgo dev
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/roguelike2d` 会写出同样的项目，见[项目模板](templates.md)。

## 它展示了什么

- 由 [`procgen`](procgen.md) 从本局种子分出的随机流生成的楼层：用走廊相连的 BSP 房间和元胞自动机洞穴，出口放在离起点最远的地面格上，所以同一个种子在每个平台上都生成同样的楼层。
- 以实体表示的角色：楼层上的每个怪物和每件掉在地上的物品都是该楼层 [`entities`](entities.md) 世界里的一个实体，由 `Position`、`Foe`、`Guard` 和 `Loot` 组件组成；每回合里怪物的部分是 `entities.Scheduler` 上的两个系统：先察觉（notice），再追猎（hunt）。
- 回合：玩家每做一个动作，每个怪物随后各行动一次。怪物在感知距离内发现玩家，沿广度优先的距离图追猎，贴身时出手；走向怪物就是攻击它。玩家沿视线看见周围，见过的格子会继续画出，只是更暗。
- 来自 [`loot`](loot.md) 的加权掉落：每层的物品格和每个怪物的掉落都从 `data/loot.yaml` 掷出，药水有软保底、最好的武器有硬保底，保底计数在楼层之间延续。
- 来自 [`stats`](stats.md) 的属性：生命、攻击和防御，武器和护甲各占一个装备槽，由 `Sheet.Refresh` 替换；限时药剂的修饰符由 `Sheet.Step` 每回合倒数一次；升级会提高基础值。
- 来自 [`ability`](ability.md) 的技能：消耗一瓶药水的饮药，以及打击所有相邻敌人的横扫，受条件和冷却约束。施法器以每秒一步运行，所以 `data/abilities.yaml` 里的每个时长都按回合计。
- 基于 [`save`](save.md) 的永久死亡：玩家每到达一层以及每走完一回合都会保存这一局，其中包括以 `entities` 快照保存的楼层角色世界和各随机流的状态，所以关掉应用再打开，这一局会从离开时的那一刻原样继续。在一击落下前退出不会撤销任何事；这一局胜利或失败时存档被删除。记录存档统计每一局，一局结束时的面板显示本局总结和记录。
- `game.yaml` 里的一份输入映射覆盖键盘和手柄，并配合来自 `controls.touch.yaml` 的 `input.TouchControls`，在视图坐标的安全区内绘制屏幕触控控件；320×180 的虚拟屏幕在手机上请求横屏方向（`cx.RequestOrientation(core.OrientationLandscape)`）。
- 测试分别用键盘、手柄和触屏把游戏玩到获胜，再玩到死亡，检查这一局的存档已删除、记录计入了这一局，从存储中恢复一局打到一半的楼层，并检查它之后的进程与从未关闭过的那一局完全相同，拒绝数值超出范围的对局存档，生成四十个种子的每一层，用两个机器人在这些种子上检查平衡，逐条检查规则，并检查每个数据文件都是规范格式。

## 操作

| | 键盘 | 手柄 | 触屏 |
| --- | --- | --- | --- |
| 移动，或攻击挡路的怪物 | 方向键、WASD | 左摇杆、方向键 | 左下角的四向方向盘 |
| 等待一回合 | 空格、`.` | 下方按键 | 右下角的 WAIT 按钮 |
| 喝一瓶药水 | Q | 左方按键 | 右下角的 QUAFF 按钮 |
| 横扫身边所有敌人 | E | 上方按键 | 右下角的 CLEAVE 按钮 |
| 一局结束后再来一局 | R、回车 | Start | “Play again”按钮 |

按住一个方向会持续行走：先走一步，之后每隔几帧再走一步。屏幕触控控件在手机和平板上一开始就会显示，在桌面上默认隐藏直到屏幕被触摸，再次按下键盘或使用手柄时会重新隐藏。

## 恢复存档

探险进度和战绩槽位分别读取。如果任一槽位从备份恢复，提示会说明最近的部分进度可能丢失。如果某个槽位没有可用副本，游戏会保留原有存档，并在本次游玩中为该槽位记录临时进度。遇到较新版本的存档时，游戏会提示更新。

打开**存档详情**可复制槽位错误、游戏版本和构建号，供技术支持使用。中英文提示文案位于 `strings/`。

## 项目结构

| 文件 | 内容 |
| --- | --- |
| `game.yaml` | 项目文件：窗口、320×180 的虚拟屏幕、输入映射、自动加载的主场景（`scenes/vault.scene.yaml`）和导出预设。 |
| `scenes/vault.scene.yaml` | 编辑器打开的手工底层宝库（`The Sunken Vault`），使用 `tilesets/dungeon.tileset.yaml` 绘制并放置 `start`、`exit` 和 `guardian` 对象。 |
| `tilesets/dungeon.tileset.yaml`、`tilesets/dungeon.png` | YAML 图块集及其图片（点亮与变暗的地面和墙壁图块），供编辑器图块面板和全部楼层绘制共用。 |
| `controls.touch.yaml` | 屏幕触控布局：四向方向盘以及 WAIT、QUAFF、CLEAVE 按钮，由 `input.TouchControls` 读取。 |
| `data/dungeon.yaml` | 玩家的初始装备和升级属性增量、楼层（程序化或场景文件）、怪物生成规则和物品，格式见下文。 |
| `data/rpg.yaml` | 玩家职业的经验曲线（`levelXP` 和 `maxLevel`）以及每种怪物的显示名称、生命、攻击、防御和经验，格式见 [`rpgdata`](rpgdata.md)。 |
| `data/stats.yaml` | 玩家的属性，以及武器、护甲和药剂施加的效果，格式见 [`stats`](stats.md)。 |
| `data/loot.yaml` | 楼层和怪物掷的掉落表，格式见 [`loot`](loot.md)。 |
| `data/abilities.yaml` | 饮药和横扫，格式见 [`ability`](ability.md)。 |
| `dungeon.go`、`data.go` | 地牢格式，以及加载五个文件并检查每个文件引用其他文件的名称。 |
| `floor.go` | 生成一层：格子、起点、出口、怪物和物品，以及距离图和视线。 |
| `actors.go` | 楼层上怪物和物品的组件，以及执行怪物回合的察觉和追猎系统。 |
| `run.go` | 一局的规则，一次一个回合，不涉及设备和绘制。 |
| `records.go` | 对局存档和记录存档、恢复对局存档时必须通过的检查，以及本局总结。 |
| `notice.go`、`strings/` | 启动时的本地化存档恢复提示和可复制的详情。 |
| `game.go`、`draw.go` | 根组件、固定步长循环、输入、HUD、一局结束时的面板和绘制。 |
| `*_test.go` | 通关测试、机器人、规则、楼层生成和数据文件。 |

地牢文件按一局下行的顺序列出楼层；除最后一层外每层都有下行楼梯，最后一层放着圣物：

```yaml
version: 2
name: The Glimmerdeep
player:
  weapon: rusty-pick
  draughts: 2
  draughtHeal: 15
  levelHealth: 5
  levelAttack: 1
  regenTurns: 5
floors:
  - name: The Mossy Galleries
    generator: bsp
    width: 40
    height: 30
    monsters: 6
    items: 5
    loot: floor-shallow
monsters:
  - id: moss-rat
    glyph: r
    color: '#84cc16'
    sense: 5
    drops: rat
    from: 1
    to: 2
    weight: 3
items:
  - id: rusty-pick
    name: rusty pick
    kind: weapon
    effect: rusty-pick
    rank: 1
    color: '#a8a29e'
```

| 字段 | 含义 |
| --- | --- |
| `player` | 起始武器和药水数、一瓶药水恢复的生命、每级给 `maxHealth` 和 `attack` 基础值增加多少，以及每恢复 1 点生命需要几回合（0 表示不恢复）。升级所需经验定义在 `data/rpg.yaml` 的 `delver` 职业上，并通过 `rpgdata.Progression` 计算。 |
| `floors` | 每层既可程序化生成（`generator` 为 `bsp` 或 `cave`，`width`/`height` 每边 16 到 96），也可从手工场景加载（`scene` 指向 `*.scene.yaml`）；另可配置生成多少怪物、掷几次 `loot` 表，以及可选的 `guardian`（站在出口上从不离开的怪物）。 |
| `monsters` | 每种怪物的 ID（对应 `data/rpg.yaml` 中提供名称、生命、攻击、防御和经验的敌人记录）、绘制用的字母和 `#rrggbb` 颜色、开始追猎的步行距离、可选的 `drops` 掉落表，以及它出现的楼层和在其中的权重；没有 `from` 和 `to` 的怪物只作为守卫出现。 |
| `items` | 每种物品的 `kind`：`weapon` 或 `armor` 在 `rank` 高于当前装备时装上并施加其属性 `effect`，`draught` 增加药水，`tonic` 施加其限时 `effect`，`shards` 是本局得分。掉落的数量就是一次掉落给多少药水或碎晶。 |

未知字段、未知的物品种类和生成器、未定义的名称以及 2 以外的版本都会被拒绝。这个文件保持规范格式：它不是 `encodeDungeon` 写出的形式时 `TestDataFilesAreCanonical` 会失败，加载一个文件再重新编码不会改变任何内容，所以评审只看到真正的改动。`TestVaultSceneIsCanonical` 和 `TestProjectPassesAssetCheck` 会检查宝库场景和地牢图块集。`TestDataFilesAgree` 检查五个文件之间互相引用的名称，包括 `data/abilities.yaml` 里的每个条件和资源，它们必须是 `run.condition` 和 `draughtPool` 能回答的。

## 从哪里改

- **楼层**：编辑 `data/dungeon.yaml` 的 `floors`。`TestFloorsAreSound` 生成四十个种子的每一层，报告不连通、出口太近或生成位置重叠的楼层；`generateFloor` 里的 `procgen.BSPConfig` 和 `procgen.CaveConfig` 可以进一步调整房间和洞穴的形状。
- **平衡**：怪物的数值、玩家的成长和掉落权重。`TestBotsWinAndLose` 在四十个种子上分别用一个清空每层的机器人和一个直奔出口的机器人游玩，前者不再获胜或后者不再死亡时失败，并在日志里记下两者的次数。
- **新的怪物或物品**：在 `data/dungeon.yaml` 加一条，装备和药剂在 `data/stats.yaml` 加它的属性效果，物品还要在掉落表里加一行。新的物品种类需要在 `run.take` 里加一个分支。
- **新的技能**：在 `data/abilities.yaml` 加一条带 `action` 的技能，在 `game.yaml` 为这个动作加绑定，并在 `run.abilityEvent` 里加它的效果。`roguelikeGame.update` 按每条技能写明的 `action` 激活它，`run.act` 使用动作携带的那个技能。新的条件或资源还需要在 `run.condition` 或 `draughtPool` 里加一个分支，并把名称加进数据检查。
- **更聪明的怪物**：`actors.go` 里的追猎系统沿一张距离图行走。新的行为就是一个新组件，再在 `run.newMonsterTurn` 构建的调度器上加一个系统，用 `entities.Before` 和 `entities.After` 排定顺序；[`ai`](ai.md) 提供行为树、[`pathfind`](pathfind.md) 提供寻路，可以做会逃跑、保持距离或巡逻的怪物。
- **操作**：键盘和手柄在 `game.yaml` 的 `input` 部分，屏幕触控控件在 `controls.touch.yaml`。`game.go` 里的 `repeatDelay` 和 `repeatEvery` 决定按住方向时走多快。
- **美术**：`draw.go` 绘制字母和图形；可以改用 `sprite.LoadAtlas` 加载图集，并绘制用 `procgen.Grid.Paint` 填好的 `tilemap.Tilemap`。
- **存档**：`records.go` 里的 `runSave` 就是对局存档，其中组件的名称由 `newActors` 注册的编解码器给出。两者任一结构改变时，提高 `saveVersion` 并给 `newSaveStore` 加上 `save.WithMigration`。
