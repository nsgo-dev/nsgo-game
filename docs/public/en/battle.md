---
title: battle
description: Run turn-based and timed battles on RPG data.
group: UI & Gameplay
order: 81
---

`github.com/nsgo-dev/nsgo-game/pkg/battle` resolves deterministic, presentation-independent turn-based and ATB gauge battles between a party and a troop. Each step or turn returns a slice of events for the game to animate in its own time, and every roll draws from a [`random.Stream`](determinism.md), so a seed and the same commands replay the same battle on every platform.

## Turn mode and ATB gauge mode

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

In `ModeTurn` (the default), `Resolve` orders commands by priority (`Command.Priority + Action.Priority`), then effective `Agility` (highest first), breaking ties by side (`PartySide` before `TroopSide`) and then fighter index. Commands for missing or already-defeated fighters are skipped.

In time-progress mode (`Rules.TurnMode == battle.ModeGauge`), call `Runner.Step(dt)` on the fixed loop to advance each living fighter's `Gauge` toward `Rules.GaugeMax` (default `100`) at `(Agility + GaugeBaseSpeed) * GaugeSpeedScale` per second, inspect `Runner.Ready()`, and execute ready fighters one turn at a time with `Runner.Act(cmd)` (or `Runner.Resolve` / `Runner.ResolveParty`).

## Actions, scopes and formulas

| Scope | Targets | Effect |
| --- | --- | --- |
| `Self` | the actor | heals / buffs actor |
| `OneAlly` | living ally at `Target` | heals / buffs target |
| `AllAllies` | every living ally | heals / buffs allies |
| `OneDeadAlly` | defeated ally at `Target` | revives / cleanses target |
| `AllDeadAllies` | every defeated ally | revives / cleanses allies |
| `OneEnemy` | living opponent at `Target` | hostile action |
| `AllEnemies` | every living opponent | hostile action |
| `RandomEnemies` | `TargetCount` random living opponents | hostile action |

`Runner.ValidateCommand` checks that the actor is alive and `Target` matches the scope.

- **Formulas**: `Action.Formula` evaluates a deterministic [`pkg/expr`](expr.md) numeric expression over `a.*` (attacker) and `b.*` (defender) fields (`hp`, `maxhp`/`max_hp`, `mp`, `maxmp`/`max_mp`, `tp`, `attack`, `defense`, `agility`, `hit_rate`, `evasion`, `crit_rate`, `Fighter.Stats`, and `Fighter.Sheet`). When `Formula` is empty, hostile actions deal `Power + Attack - Defense` (at least 1) and friendly actions heal `Power`.
- **Hit, evasion, elements, variance and criticals**: `HitType` (`certain`, `physical`, `magical`), `Accuracy`, `HitFormula`, `Rules.HitFormula`, `Evasion` / `Rules.EvasionFormula`, `Element` multipliers from `Fighter.Elements` and `Rules.ElementChart`, `Variance`, `NoCrit`, `CritFormula`, `Rules.CriticalChance`, and `Rules.CriticalMultiplier` all draw from `Runner.RNG`.
- **Damage types and effects**: `DamageType` supports `none`, `hp_damage`, `mp_damage`, `hp_recover`, `mp_recover`, `hp_drain`, and `mp_drain`. `Action.Effects` runs `rpgdata.SkillEffect` entries (`heal`, `add_state`, `remove_state`, `stat_change`).
- **Costs, items, guard and escape**: `Action.Costs` (`ability.Cost` for `mp`, `tp`, `hp`, or custom stats) and `Action.Cost` (MP) emit `NoMP` when unaffordable; `Action.ItemID` consumes 1 unit from `Runner.Bag` or emits `NoItem`; `battle.GuardAction()` halves incoming HP damage for one turn; `battle.EscapeAction()` / `Runner.TryEscape()` rolls `Rules.EscapeFormula` or `Rules.EscapeChance` unless `Rules.DisableEscape` is set. Only party fighters escape: `ValidateCommand` refuses a troop fighter's escape command and `Resolve` / `Act` skip it.

## Rules and states in YAML

`ParseRules` / `EncodeRules` (`RulesVersion = 1`) and `ParseStates` / `EncodeStates` (`StatesVersion = 1`) read and write versioned YAML files validated against published JSON Schemas (`battle-rules.v1.json` and `battle-states.v1.json`), returning `*loaderr.Error` diagnostics on invalid fields. `StatesFile.ValidateRefs` checks `StateDef.Effect` references against a `stats.File`.

States support:

- **Restrictions**: `none`, `cannot_act` (`StateBlocked`), `attack_enemy`, `attack_anyone`, and `attack_ally`, resolved by `State.Priority` (ties favor `cannot_act`).
- **Per-turn ticks and stacking**: `HPTick`, `MPTick`, `HPRatioTick`, `MPRatioTick`, and `MaxStacks`.
- **Stat modifiers and removal**: inline `stats.Modifier`s or named `stats.Effect`s on `Fighter.Sheet`, `Turns` expiry (`StateExpired`), `RemoveOnDamageChance`, and `RemoveAtBattleEnd` (`StateRemoved`).

## Enemy AI, troop events, rpgdata and rewards

- **Helpers**: `ActionFromSkill`, `ActionFromItem`, `FighterFromEnemy`, `FighterFromActor`, and `TroopFromRecord` connect [`pkg/rpgdata`](rpgdata.md) and [`pkg/inventory`](inventory.md) directly to `Runner`.
- **Enemy AI**: `PlanEnemyCommand`, `PlanTroopCommands`, and `ResolveParty` evaluate `rpgdata.EnemyAction` weights and conditions (`always`, `turn`, `hp_ratio`, `state`), filter unaffordable skills, and choose targets deterministically on `Runner.RNG`.
- **Troop events**: `CheckTroopEvents` evaluates `Runner.TroopEvents` conditions during combat, emits `TroopEventTriggered`, invokes `OnTroopEvent`, and runs named command lists via `Runner.FlowCommands.StartList(ev.Script)` from [`pkg/flow`](flow.md). One list runs at a time: while a list is running or paused on a say or a choice, a matching event with a script stays unfired and is checked again later. A script that cannot start, such as an unknown list name, emits `TroopEventFailed` with `Event.Error` instead of `TroopEventTriggered`.
- **Rewards**: once `Runner.Won` is true, `Runner.ClaimRewards` totals `Experience` and `Gold`, rolls defeated enemies' `Drops` tables via `Runner.LootRoller` or `Runner.LootLibrary` ([`pkg/loot`](loot.md)), awards XP to living party members' `rpgdata.Progression` (updating `stats.Sheet` and `Fighter.SkillIDs`), and returns `Rewards`. The call is all or nothing: an unknown drop table or a failed experience award returns an error with nothing granted, rolled or claimed, so it can be retried.

## Saving and replay

`Runner.Snapshot` (`SnapshotVersion = 1`) copies fighters, turn state, ATB gauges, active states and stat buffs, fired troop events, active `FlowCommands` state, `LootRoller` pity counters, `stats.Sheet` and `rpgdata.Progression` snapshots, and `random.State`, and marshals to JSON for save slots. `Runner.Restore` restores all of them so the battle resumes and replays identically.

The [`rpg2d`](template-rpg2d.md) template runs its turn-based fights through `pkg/battle`.
