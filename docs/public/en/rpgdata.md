---
title: rpgdata
description: Classes, enemies, skills, states and formulas in YAML files.
group: UI & Gameplay
order: 72
---

`game/rpgdata` reads and writes an RPG's versioned YAML database: classes with experience and stat curves, learned skills and passive traits, actors with starting equipment, skills with scopes, resource costs, formulas and effects, enemies with drops and weighted AI action patterns, and troops with positions and battle events. `Progression` tracks a character's level and experience, updates a `stats.Sheet`, reports level-up events and learned skills, and supports `Snapshot`/`Restore`.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
```

The data model is engine-agnostic: both turn-based games and real-time or roguelike games can use `pkg/rpgdata` without a turn-based battle runner. The `rpg2d` and `roguelike2d` project templates use it for their foes and progression.

## Loading a database

Records can live in one combined YAML file (`Parse`/`Encode`) or in one versioned YAML file per category (`classes.yaml`, `actors.yaml`, `skills.yaml`, `enemies.yaml`, `troops.yaml`) loaded with `LoadDir` or `LoadFS`:

```go
// Single combined file:
data, err := os.ReadFile("data/rpg.yaml")
if err != nil {
	return err
}
db, err := rpgdata.Parse(data)
if err != nil {
	return loaderr.WithFile(err, "data/rpg.yaml")
}

// Or one file per category in a directory (with optional cross-package ref checks):
db, err = rpgdata.LoadDirWithRefs("data/rpg", rpgdata.ExternalRefs{
	Stats:      statsFile,
	Items:      itemCatalog,
	EquipSlots: equipSlots,
	Loot:       lootLibrary,
})
```

`Parse`, `LoadDir` and `LoadFS` refuse empty files, unknown fields, versions other than `rpgdata.CurrentVersion`, trailing YAML documents (reported at the `---` line), invalid expressions or out-of-range values, and broken cross-references. Every validation error is a `*loaderr.Error` carrying the file, field path and line (such as `actors.yaml` at `actors[0].class` or `enemies.yaml` at `enemies[0].actions[0].skill`). `Encode` and `SaveDir` validate and write deterministic 2-space YAML that round-trips byte for byte.

Standalone category files can also be parsed and encoded individually with `ParseClasses`/`EncodeClasses`, `ParseActors`/`EncodeActors`, `ParseSkills`/`EncodeSkills`, `ParseEnemies`/`EncodeEnemies` and `ParseTroops`/`EncodeTroops`.

`Validate` and `ValidateRefs` check that:

- IDs are non-empty and unique within each category, so an actor and a class may share one;
- every class learned skill and every enemy action names a skill, every actor names a class, and every troop member names an enemy;
- an actor's level and a learned skill's level are 1 or more and at most the effective `maxLevel` when capped; an actor's `maxLevel` cannot exceed its class's `maxLevel`;
- a class sets at most one of `levelXP` or `expCurve` (`table` of positive integers or a `pkg/expr` numeric formula over `level`), and a stat cannot appear in both `stats` and `statCurves`;
- each skill scope is `self`, `one_enemy`, `all_enemies`, `one_ally`, `all_allies`, or `random_enemies` (either `"random_enemies: n"` or `scope: random_enemies` with `targetCount: n`), `formula` parses cleanly in `pkg/expr`, `costs` have unique resources with positive finite amounts, `variance` is in `[0, 100]`, and every effect is valid;
- enemies have `hp` of 1 or more, non-negative `attack`, `defense`, `experience` and `gold`, positive action weights, and valid conditions (`always`, `turn`, `hp_ratio`, `state`);
- each troop has at least one member and uniquely identified battle events with valid conditions and scripts;
- when `ExternalRefs` are supplied, class and enemy `traits` exist in `stats.File`, actor `equipment` items exist in `inventory.Catalog` and match their slot kind, and enemy `drops` exist in `loot.Library`.

## Looking up records and evaluating formulas

`db.Class(id)`, `db.Actor(id)`, `db.Skill(id)`, `db.Enemy(id)` and `db.Troop(id)` return the record with that ID, or nil when absent:

```go
for _, m := range db.Troops[0].Members {
	foe := db.Enemy(m.Enemy)
	spawn(foe.HP, foe.Attack, foe.Defense, m.X, m.Y)
}
```

The pointer points into the database's slice, so changes show through it and appending to or replacing the slice invalidates it.

`Skill.EvalFormula(casterSheet, targetSheet)` and `EvalFormulaMap(formula, a, b)` evaluate a skill's `pkg/expr` formula over `a.<stat>` (user) and `b.<stat>` (target) stats. `Skill.ParseScope()` returns the canonical scope kind and random target count. `ActionCondition.Matches(turn, hpRatio, hasState)` evaluates enemy action and troop event conditions.

## Levels, curves, stats and progression

A class computes experience per level from either:

- linear `levelXP` (level `n` to `n+1` needs `n × levelXP`),
- `expCurve.table` (explicit per-level XP thresholds, repeating the last entry past the end), or
- `expCurve.formula` (a deterministic `pkg/expr` expression over `level`, such as `level * level * 50`).

`Class.ExperienceForNext(level)` and `Class.TotalExperienceFor(level)` query the curve at any level. `Class.StatAt(name, level)` reads either `stats[name]` (clamped to `[1, len]`) or evaluates `statCurves[name]` over `level`.

`Progression` tracks level and experience, updates a `stats.Sheet`, reports `LevelUpEvent`s with learned skills, and supports `Snapshot`/`Restore` for saves:

```go
prog, err := rpgdata.NewActorProgression(db, "alaric")
if err != nil {
	return err
}
if err := prog.ApplyToSheet(sheet); err != nil {
	return err
}
if err := prog.ApplyTraits(sheet, statsFile, ""); err != nil {
	return err
}

events, err := prog.GainExperience(300, sheet)
for _, ev := range events {
	fmt.Printf("Reached level %d, learned %v\n", ev.Level, ev.SkillsLearned)
}

snap := prog.Snapshot()
// Persist snap as JSON or YAML, then restore later:
if err := prog.RestoreAndApply(snap, sheet); err != nil {
	return err
}
```

For games without a `Class` record, `NewProgression(level, maxLevel, levelXP)` and `AddExperience` remain available with the linear rule.

## Editing in the Data Table panel

Both combined RPG database files (`rpg.yaml`) and per-category files (`classes.yaml`, `actors.yaml`, `skills.yaml`, `enemies.yaml`, `troops.yaml`) open directly in the editor's Data Table panel. Combined files show category tabs (`classes`, `actors`, `skills`, `enemies`, `troops`) for switching tables, validate edits against `rpgdata` rules with undo/redo, and save deterministically without losing nested fields.

## File format

The format's entry on [File formats](formats.md#rpg-database) shows a full example.

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | `1` | Schema version |
| `classes[].id` | string | Unique among classes |
| `classes[].name` | string, optional | Display name or localization key |
| `classes[].maxLevel` | int, optional | Level cap, 0 or absent for none |
| `classes[].levelXP` | int, optional | Linear experience scale, mutually exclusive with `expCurve` |
| `classes[].expCurve` | `{table: [int]}` or `{formula: string}`, optional | Table or `pkg/expr` formula over `level` for XP per level |
| `classes[].stats` | map of stat name to list of int, optional | Stat base values at level 1, 2 and onward |
| `classes[].statCurves` | map of stat name to expression string, optional | `pkg/expr` formula over `level` for stat base values |
| `classes[].skills[].id` | string | A skill listed under `skills` |
| `classes[].skills[].level` | int | Level the skill is learned at |
| `classes[].traits` | list of string, optional | Passive effect names from a `stats` file |
| `actors[].id` | string | Unique among actors |
| `actors[].name` | string | Display name or localization key |
| `actors[].class` | string | A class listed under `classes` |
| `actors[].level` | int, optional | Initial level, 1 when absent |
| `actors[].maxLevel` | int, optional | Actor level cap override (at most the class's `maxLevel`) |
| `actors[].equipment` | map of slot name to item ID, optional | Starting gear referencing `inventory` items and slots |
| `skills[].id` | string | Unique among skills |
| `skills[].name` | string | Display name or localization key |
| `skills[].scope` | string | `self`, `one_enemy`, `all_enemies`, `one_ally`, `all_allies`, or `random_enemies` (`"random_enemies: n"`) |
| `skills[].targetCount` | int, optional | Random target count when `scope` is `random_enemies` without `: n` |
| `skills[].formula` | string, optional | `pkg/expr` damage or healing formula over `a.*` and `b.*` |
| `skills[].cost` | int, optional | Shorthand MP cost |
| `skills[].costs` | list of `{resource, amount}`, optional | Multi-resource costs reusing `ability.Cost` |
| `skills[].hitType` | string, optional | `certain`, `physical` or `magical` |
| `skills[].damageType` | string, optional | `none`, `hp_damage`, `mp_damage`, `hp_recover`, `mp_recover`, `hp_drain` or `mp_drain` |
| `skills[].element` | string, optional | Element name, such as `fire` |
| `skills[].variance` | int, optional | Damage variance percentage in `[0, 100]` |
| `skills[].critical` | bool, optional | Whether the skill can land a critical hit |
| `skills[].effects[]` | list of `{kind, state, stat, amount, ratio, chance, turns}`, optional | `heal`, `add_state`, `remove_state` or `stat_change` |
| `enemies[].id` | string | Unique among enemies |
| `enemies[].name` | string | Display name or localization key |
| `enemies[].hp` | int | Hit points, 1 or more |
| `enemies[].attack` | int, optional | Attack stat, 0 or more |
| `enemies[].defense` | int, optional | Defense stat, 0 or more |
| `enemies[].stats` | map of stat name to int, optional | Additional named enemy stats |
| `enemies[].experience` | int, optional | Experience it gives |
| `enemies[].gold` | int, optional | Gold it gives |
| `enemies[].drops` | string, optional | `loot` table ID rolled on defeat |
| `enemies[].traits` | list of string, optional | Passive effect names from a `stats` file |
| `enemies[].actions[]` | list of `{skill, weight, condition}`, optional | Weighted battle AI actions with `always`, `turn`, `hp_ratio` or `state` conditions |
| `troops[].id` | string | Unique among troops |
| `troops[].name` | string, optional | Display name or localization key |
| `troops[].members[].enemy` | string | An enemy listed under `enemies` |
| `troops[].members[].x`, `y` | int | Position |
| `troops[].events[]` | list of `{id, condition, script, once}`, optional | Conditional battle events |
