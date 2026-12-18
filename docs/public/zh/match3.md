---
title: 三消棋盘
description: 带特殊棋子、障碍、提示和可回放步骤的三消棋盘。
group: 界面与玩法
order: 90
---

`pkg/match3` 提供基于 `random.Stream` 的确定性三消棋盘，包含版本化 YAML 关卡、匹配形状识别（`line3`、`line4`、`line5`、`L` 与 `T`）、可扩展的特殊棋子与交换组合规则、多血量障碍物（`jelly`、`ice`、`chain`、`crate`）、跨空洞与绕过障碍物的重力下落、逐步级联结算、按分数排序的提示、基于种子的死局洗牌、可存档快照以及无头难度模拟与求解工具。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/match3"
```

> **稳定性**：`pkg/match3` 处于实验阶段；见[API 稳定性](stability.md)。

## 创建棋盘与逐步播放级联动画

使用 `match3.ParseLevel` 或 `match3.LoadLevelFS` 加载关卡（见[三消关卡](match3-levels.md)），再将关卡与 `*random.Stream` 传入 `match3.NewBoard`。当关卡省略 `layout` 时，`NewBoard` 会生成初始无三连且至少存在一步合法交换的棋盘。

`Board.Swap(a, b)` 会校验交换、以确定性顺序结算完整级联，并返回包含有序 `Step` 列表的 `Resolution`。每个 `Step` 记录：

- `Combo` — 从 1 开始的级联连击波次
- `Matches` — 本波检测到的匹配组，含 `Shape`、`Orientation`、`Color`、`Cells` 与 `Origin`
- `SpecialsCreated` — 在匹配原点生成的特殊棋子（在本波消除中受到保护）
- `SpecialsTriggered` — 按确定性广度优先连锁顺序触发的特殊棋子与特殊组合
- `Cleared` — 按 `(Y, X)` 排序的已消除棋子列表
- `BlockerDamage` — 本波对 `jelly`、`ice`、`chain` 与 `crate` 造成的伤害与剩余血量
- `ItemsCollected` — 到达出口格并被收集的下落物品
- `Falls` — 受重力纵向或斜向移动的既有棋子（`From` -> `To`）
- `Spawns` — 从各列生成器进入棋盘的新棋子（`From.Y < spawner.row` -> `To`）
- `Score` — 本波获得的分数（已乘以连击倍率）

视图层（如 `examples/slidegem`）可以按顺序逐波播放 `res.Steps`，结合 `pkg/tween` 与 `pkg/particles` 呈现平滑动画，同时保持核心规则完全确定。

## 匹配形状、特殊棋子与自定义规则

`Board.FindMatches` 会将同色相交的横向与纵向连续段合并为同一匹配组，并归类其 `Shape`：

| 形状 | 图样 | 默认生成特殊棋子（`DefaultRules`） |
| --- | --- | --- |
| `line3` | 横向或纵向 3 连 | 无 |
| `line4` | 横向或纵向 4 连 | `line_h`（整行消除）或 `line_v`（整列消除） |
| `L` | 横纵连续段在端点相交成 L 形 | `area`（3×3 范围爆炸） |
| `T` | 横纵连续段在非端点相交（T 形或十字形） | `area`（3×3 范围爆炸） |
| `line5` | 5 连及更长直线（或含 5 连的复合匹配） | `color`（无色清色炸弹） |

`DefaultRules` 内置的特殊交换组合：

- `line` + `line`：十字消除目标所在行与列
- `line` + `area`：巨型十字消除 3 行与 3 列
- `area` + `area`：5×5 范围爆炸
- `color` + 普通棋子：消除棋盘上所有该颜色的棋子
- `color` + `line` / `area`：在对应颜色的每个格子上触发该特殊效果
- `color` + `color`：清空棋盘上所有可玩格子

游戏可以在 `*RuleSet` 上通过 `RegisterCreation`、`RegisterSpecial`、`RegisterCombo` 与 `SetScoring` 注册自定义生成、触发、组合与计分规则，并通过 `match3.WithRules(rules)` 传入棋盘。

## 障碍物与重力规则

| 类型 | 容纳棋子 | 可交换 | 可下落 | 可匹配 | 受损方式 |
| --- | --- | --- | --- | --- | --- |
| `jelly` | 是（底层果冻） | 是 | 是 | 是 | 同格棋子被消除或被特殊效果命中 |
| `chain` | 是（锁链） | 否 | 否 | 是 | 参与匹配（扣除锁链血量而不消除棋子）或被特殊效果命中 |
| `ice` | 是（冰封） | 否 | 否 | 否 | 正交相邻格发生匹配或被特殊效果命中 |
| `crate` | 否（实体木箱） | 否 | 否 | 否 | 正交相邻格发生匹配或被特殊效果命中 |

同一个格子可以同时拥有一层 `jelly` 底层与一个前景障碍物（`ice`、`chain` 或 `crate`）。重力下落时，棋子会垂直跨越遮罩空洞（`X`）且永不停留在空洞中，遇到固定前景障碍物时停止，各列生成器补充可达空位，并让两侧棋子斜向滑入障碍物下方的空位，确保填充过程完全确定。

## 提示、死局检测与洗牌

- `Board.ValidMoves()` 返回所有合法交换，并按首波即时得分降序排列（平局时依次按组合、形状等级与坐标顺序确定性决胜）。
- `Board.Hint()` 返回得分最高的合法交换。
- `Board.Dead()` 判断当前是否没有任何合法交换。
- `Board.Reshuffle()`（或 `Board.EnsurePlayable()`）使用棋盘自带的 `random.Stream` 重新排布可移动棋子，同时保持所有空洞、障碍物、不可移动棋子与下落物品原位不动，并在棋盘几何允许时保证洗牌后无即时三连且至少存在一步合法交换。

## 快照与存档

`Board.Snapshot()` 返回可序列化为 JSON 与 YAML 的 `Snapshot`（`SnapshotVersion = 1`），记录格子、障碍物、果冻、分数、步数与时间限制、目标进度以及完整的 `random.State`。`Board.Restore(snap)` 会原子校验快照（非法时返回包装 `ErrInvalidSnapshot` 的错误且不修改棋盘），并在恢复后产生按位一致的后续级联与洗牌结果。

## 无头难度模拟与求解

- `match3.Simulate(level, opts)` 使用可插拔策略（`PolicyGoalFirst`、`PolicyBestScore`、`PolicyRandom` 或自定义 `Policy`）运行确定性无头对局，统计胜率、步数最小/最大/均值/中位数、分数分布、洗牌次数与最大连击。
- `match3.Solve(board, opts)` 在不修改原棋盘的前提下克隆状态并执行有界广度优先或束搜索，返回通关交换序列，便于验证关卡可解性。
- 借助 `Board.StateKey()`、`Board.GoalProgress()`、`Board.Won()`、`Board.Lost()`、`Board.ValidMoves()` 与 `Board.Clone()`，可将 `*match3.Board` 轻松适配为 `pkg/tooling/playtest` 的 `playtest.PuzzleState` 与 `playtest.PuzzleScorer`。
