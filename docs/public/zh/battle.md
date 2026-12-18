---
title: battle
description: 用 RPG 数据运行回合制和计时制战斗。
group: 界面与玩法
order: 81
---

`github.com/nsgo-dev/nsgo-game/pkg/battle` 解析队伍与敌群之间与表现无关的确定性回合制与 ATB 读条战斗。每个回合或步进返回一组事件，由游戏按自己的节奏播放动画；所有随机判定都从 [`random.Stream`](determinism.md) 取数，因此同一个种子和同样的指令在所有平台上都会重现同一场战斗。

## 回合模式与 ATB 读条模式

```go
r := battle.New(
	[]battle.Fighter{{ID: "hero", HP: 30, MaxHP: 30, MP: 6, Attack: 5, Agility: 7}},
	[]battle.Fighter{{ID: "slime", HP: 12, MaxHP: 12, Defense: 1, Attack: 3, Agility: 4}},
	battle.Rules{CriticalChance: 0.1},
	random.New(42),
)
slash := battle.Action{ID: "slash", Scope: battle.OneEnemy, Power: 4, Accuracy: 0.9}
bite := battle.Action{ID: "bite", Scope: battle.OneEnemy, Power: 2}
events := r.Resolve([]battle.Command{
	{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: slash, Target: 0},
	{Actor: battle.Ref{Side: battle.TroopSide, Index: 0}, Action: bite, Target: 0},
})
```

在 `ModeTurn`（默认）下，`Resolve` 先按优先级（`Command.Priority + Action.Priority`）再按有效 `Agility` 从高到低执行指令；敏捷相同时队伍先于敌群，再按下标从小到大。指向不存在或已倒下战斗者的指令会被跳过。

在时间进度模式（`Rules.TurnMode == battle.ModeGauge`）下，在固定步长循环上调用 `Runner.Step(dt)` 以每秒 `(Agility + GaugeBaseSpeed) * GaugeSpeedScale` 的速率推进存活战斗者的 `Gauge` 直至 `Rules.GaugeMax`（默认 `100`），通过 `Runner.Ready()` 读取就绪单位，并用 `Runner.Act(cmd)`（或 `Runner.Resolve` / `Runner.ResolveParty`）按就绪顺序执行行动。

## 行动、范围与公式

| 范围 | 目标 | 效果 |
| --- | --- | --- |
| `Self` | 行动者自己 | 治疗或增益自身 |
| `OneAlly` | `Target` 处存活的友方 | 治疗或增益目标 |
| `AllAllies` | 所有存活的友方 | 治疗或增益所有友方 |
| `OneDeadAlly` | `Target` 处倒下的友方 | 复活或净化目标 |
| `AllDeadAllies` | 所有倒下的友方 | 复活或净化所有倒下友方 |
| `OneEnemy` | `Target` 处存活的对手 | 敌对行动 |
| `AllEnemies` | 所有存活的对手 | 敌对行动 |
| `RandomEnemies` | `TargetCount` 名随机存活对手 | 敌对行动 |

`Runner.ValidateCommand` 会校验行动者存活且 `Target` 符合范围要求。

- **公式**：`Action.Formula` 使用 [`pkg/expr`](expr.md) 求值基于 `a.*`（攻方）和 `b.*`（守方）的数值表达式（支持 `hp`、`maxhp`/`max_hp`、`mp`、`maxmp`/`max_mp`、`tp`、`attack`、`defense`、`agility`、`hit_rate`、`evasion`、`crit_rate`、`Fighter.Stats` 与 `Fighter.Sheet`）。未设置 `Formula` 时，敌对行动造成 `Power + Attack - Defense`（至少为 1）点伤害，友方行动回复 `Power`。
- **命中、闪避、属性、浮动与暴击**：`HitType`（`certain`、`physical`、`magical`）、`Accuracy`、`HitFormula`、`Rules.HitFormula`、`Evasion` / `Rules.EvasionFormula`、`Fighter.Elements` 与 `Rules.ElementChart` 属性倍率、`Variance`、`NoCrit`、`CritFormula`、`Rules.CriticalChance` 与 `Rules.CriticalMultiplier` 全部从 `Runner.RNG` 抽样。
- **伤害类型与效果**：`DamageType` 支持 `none`、`hp_damage`、`mp_damage`、`hp_recover`、`mp_recover`、`hp_drain` 与 `mp_drain`。`Action.Effects` 执行 `rpgdata.SkillEffect`（`heal`、`add_state`、`remove_state`、`stat_change`）。
- **消耗、道具、防御与逃跑**：`Action.Costs`（用于 `mp`、`tp`、`hp` 或自定义属性的 `ability.Cost`）与 `Action.Cost`（MP）不足时产生 `NoMP`；`Action.ItemID` 从 `Runner.Bag` 消耗 1 个道具，不足时产生 `NoItem`；`battle.GuardAction()` 在一回合内使受到的 HP 伤害减半；`battle.EscapeAction()` / `Runner.TryEscape()` 在未设置 `Rules.DisableEscape` 时按 `Rules.EscapeFormula` 或 `Rules.EscapeChance` 判定逃跑。只有队伍一方能逃跑：`ValidateCommand` 拒绝敌群成员的逃跑指令，`Resolve` / `Act` 会跳过它。

## YAML 规则与状态

`ParseRules` / `EncodeRules`（`RulesVersion = 1`）与 `ParseStates` / `EncodeStates`（`StatesVersion = 1`）读写带版本号的 YAML 文件，并按已发布的 JSON Schema（`battle-rules.v1.json` 与 `battle-states.v1.json`）校验，出错时返回定位到字段和行号的 `*loaderr.Error`。`StatesFile.ValidateRefs` 会检查 `StateDef.Effect` 是否存在于 `stats.File` 中。

状态支持：

- **行动限制**：`none`、`cannot_act`（产生 `StateBlocked`）、`attack_enemy`、`attack_anyone` 与 `attack_ally`，由 `State.Priority` 决定生效顺序（同优先级时 `cannot_act` 优先）。
- **每回合跳字与叠加**：`HPTick`、`MPTick`、`HPRatioTick`、`MPRatioTick` 与 `MaxStacks`。
- **属性修正与解除**：通过 `Fighter.Sheet` 施加内联 `stats.Modifier` 或具名 `stats.Effect`，以及 `Turns` 到期（`StateExpired`）、`RemoveOnDamageChance` 受击解除与 `RemoveAtBattleEnd` 战后清除（`StateRemoved`）。

## 敌人 AI、敌群事件、rpgdata 与奖励

- **桥接辅助函数**：`ActionFromSkill`、`ActionFromItem`、`FighterFromEnemy`、`FighterFromActor` 与 `TroopFromRecord` 将 [`pkg/rpgdata`](rpgdata.md) 和 [`pkg/inventory`](inventory.md) 记录直接转换为战斗对象。
- **敌人 AI**：`PlanEnemyCommand`、`PlanTroopCommands` 与 `ResolveParty` 按 `rpgdata.EnemyAction` 的权重和条件（`always`、`turn`、`hp_ratio`、`state`）筛选可负担技能，并在 `Runner.RNG` 上确定性地选择目标。
- **敌群事件**：`CheckTroopEvents` 在战斗中检查 `Runner.TroopEvents` 条件，产生 `TroopEventTriggered` 事件、调用 `OnTroopEvent`，并通过 [`pkg/flow`](flow.md) 的 `Runner.FlowCommands.StartList(ev.Script)` 执行具名指令列表。同一时间只运行一个列表：列表正在运行或停在对话、选项上时，带脚本的匹配事件保持未触发，之后再检查。脚本无法启动（例如列表名不存在）时产生带 `Event.Error` 的 `TroopEventFailed`，而不是 `TroopEventTriggered`。
- **奖励**：在 `Runner.Won` 为 true 后，`Runner.ClaimRewards` 汇总已击败敌人的 `Experience` 和 `Gold`，通过 `Runner.LootRoller` 或 `Runner.LootLibrary`（[`pkg/loot`](loot.md)）抽取 `Drops` 掉落表，将经验发放给存活队员的 `rpgdata.Progression`（同步更新 `stats.Sheet` 和 `Fighter.SkillIDs`），并返回 `Rewards`。整个调用要么全部生效、要么不生效：掉落表不存在或经验发放失败时返回错误，不发放、不抽取、也不标记为已领取，可以重试。

## 存档与回放

`Runner.Snapshot`（`SnapshotVersion = 1`）复制战斗者、回合计数、ATB 读条、激活状态与属性增益、已触发敌群事件、运行中的 `FlowCommands` 状态、`LootRoller` 保底计数、`stats.Sheet` 与 `rpgdata.Progression` 快照以及 `random.State`，并可序列化为 JSON 写入存档槽。`Runner.Restore` 恢复上述全部状态，使战斗无缝继续并完全一致地回放。

[`rpg2d`](template-rpg2d.md) 模板已改用 `pkg/battle` 运行其回合制战斗。
