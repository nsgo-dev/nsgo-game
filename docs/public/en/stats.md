---
title: stats
description: Stats with modifiers, timed effects, stacking and immunities.
group: UI & Gameplay
order: 65
---

`game/stats` keeps an entity's gameplay stats and deterministic gameplay effects: named base values changed by additive, multiplicative and override modifiers, instant and periodic base changes, stacking rules, granted gameplay tags, immunity, ongoing suppression and chance rolls. Values are recomputed the moment anything changes, and every timer counts fixed steps so pauses, replays and rollback stay exact.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/stats"
```

## A sheet of stats

A `Sheet` holds one entity's stats in the order they were defined:

```go
hero, err := stats.NewSheet(
	stats.Def{Name: "health", Base: 100, Min: stats.Float(0), Max: stats.Float(100)},
	stats.Def{Name: "attack", Base: 12},
	stats.Def{Name: "speed", Base: 5, Min: stats.Float(0), Max: stats.Float(20)},
)

hero.Value("attack") // 12
hero.SetBase("attack", 14)
```

`Value` is a cached read; it never recomputes. `Lookup` also reports whether the stat exists, `Base` returns the value before modifiers, and `Stats` lists the names. The zero `Sheet` is ready to use with `Define`.

## Modifiers and how they stack

A `Modifier` names a stat, an `Op` and a value. Each one is added from a source, a free-form tag such as `"equip:weapon"` or `"buff:haste"`:

| Op | YAML | Effect |
| --- | --- | --- |
| `OpAdd` | `add` | Adds its value to the base |
| `OpMul` | `mul` | Multiplies by its value after every addition |
| `OpOverride` | `override` | Replaces the result, ignoring adds and muls |

A stat's value is:

```
clamp((base + sum of add values) × product of mul values)
```

While any override is on the stat, the value is instead `clamp(override value)`, where the override with the highest `Priority` wins and, among equal priorities, the one added last. `clamp` applies the stat's `Min` and `Max` when they are set, to overrides too. Apart from breaking a tie between overrides, the order modifiers are added in matters only for floating-point rounding: adds and muls are applied in that order, so `0.1 + 0.2 + 0.3` and `0.3 + 0.1 + 0.2` can differ in the last digit. Compare values with a tolerance when that matters. A sum or product that overflows `float64` saturates at the largest finite value of its sign, so a value is always finite and within its bounds.

| Base | Modifiers | Value |
| --- | --- | --- |
| 10 | add 5, add 3, add −2 | 16 |
| 10 | mul 2, mul 1.5 | 30 |
| 10 | mul 2, add 5, mul 1.5, add 3 | (10 + 8) × 3 = 54 |
| 10 | add 5, override 7, mul 3 | 7 |
| 10 | override 1 (priority 5), override 2 (priority 9) | 2 |
| 10, max 25 | mul 3 | 25 |

```go
sword, _ := hero.Add("equip:weapon", stats.Modifier{Stat: "attack", Op: stats.OpAdd, Value: 8})
hero.Add("equip:ring", stats.Modifier{Stat: "attack", Op: stats.OpMul, Value: 1.5})
hero.Value("attack") // (14 + 8) × 1.5 = 33

hero.Remove(sword)               // one modifier by its ID
hero.RemoveSource("equip:ring")  // every modifier and effect from a source
hero.Clear()                     // all of them
```

`Add` refuses an unknown stat (`ErrUnknownStat`), an unknown op (`ErrInvalidOp`) and a NaN or infinite value (`ErrInvalidValue`). `Modifiers` lists what is on the sheet in the order it was added, with each modifier's ID, source and remaining steps.

## Timed modifiers on the fixed step

`AddTimed` adds a modifier that lasts a number of calls of `Step`. Call `Step` once from each `gameloop.Loop` update; the modifier is removed by exactly the n-th `Step` after it was added, and the stat is recomputed in that same step:

```go
hero.AddTimed("buff:haste", stats.Modifier{Stat: "speed", Op: stats.OpMul, Value: 2}, 180)

loop := &gameloop.Loop{Rate: 60, Update: func(dt time.Duration) {
	hero.Step() // haste ends on the 180th update: 3 seconds at 60 Hz
}}
```

Because time is counted in steps rather than durations, a paused loop pauses every buff and periodic effect, and a replay ends them on the same step. `Remaining(id)` returns how many steps a modifier has left (0 for one without a limit). `Steps` returns how many times `Step` has run.

## Gameplay effects

An `Effect` is data describing an instant, timed or infinite change applied from a source:

- **Instant (`kind: instant`)**: modifies stat base values once (clamped to each stat's `min`/`max` when set) and does not remain on the sheet. `Apply` returns a unique monotonic `EffectHandle` for cue deduplication.
- **Timed (`kind: timed`, `steps > 0`)** and **infinite (`kind: infinite`)**: stay on the sheet until they expire or are removed via `RemoveEffect`, `RemoveEffectsByTag`, `RemoveSource` or `Clear`.
  - Without `period`, they add modifiers scaled by the stack count (`add` multiplies by stacks, `mul` multiplies `stacks` times, `override` stays constant), so removing or expiring them restores the stat exactly.
  - With `period > 0`, each periodic tick modifies stat base values (scaled by stacks). Set `tickOnApply: true` to run an immediate tick on application as well.

```go
poison := stats.Effect{
	Name:      "poison",
	Kind:      stats.EffectTimed,
	Steps:     300, // 5s at 60 Hz
	Period:    60,  // 1s period -> 5 ticks total
	GrantTags: []string{"status.debuff.poison"},
	Stacking: &stats.Stacking{
		Limit:     3,
		By:        stats.StackBySource,
		OnReapply: stats.ReapplyRefresh,
		Period:    stats.PeriodKeep,
		OnExpire:  stats.ExpireOne,
	},
	Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
}
handle, err := target.Apply("hero-1", poison)
```

`Apply` checks rules in a fixed deterministic order before applying:

1. **Validation**: returns a Go error without mutating the sheet.
2. **Immunity (`immuneTo`)**: if any active non-suppressed effect's `immuneTo` tag query matches the incoming effect's `tags` or `grantTags`, the effect is refused (`RefuseImmune`).
3. **Require (`require`)**: checked once on application against the target sheet's active tags; if false, refused (`RefuseRequirement`).
4. **Stacking limit (`stacking.limit`)**: if the active stack or instance cap is already reached and `atLimit` is `refuse` (default), refused (`RefuseStackLimit`); with `atLimit: reapply`, the application proceeds to `chance` and updates an existing instance without adding a stack.
5. **Chance (`chance`)**: drawn from `Sheet.Random` (`*random.Stream`) only after immunity, require and stacking pass, so refused applications never perturb the random stream.

Refused applications emit `EventEffectRefused` and return `(0, nil)`.

### Stacking policies

When `stacking` is set on a timed or infinite effect:

- `by`: `target` (default) merges applications of the same effect name across all sources; `source` keeps an independent stack count per `(effect name, source)`.
- `limit`: maximum stack count (or maximum separate instances when `onReapply: separate`).
- `onReapply`: `refresh` (default, resets duration to `steps`), `extend` (adds `steps`), `keep` (leaves remaining duration unchanged), or `separate` (creates independent instances up to `limit`).
- `atLimit`: `refuse` (default, refuses overflow with `EventEffectRefused` and `RefuseStackLimit`) or `reapply` (keeps the stack or instance count unchanged, applies `onReapply`'s duration rule—or refreshes the instance with the least remaining steps in `separate` mode—and emits `EventEffectRefreshed`).
- `period`: `keep` (default, preserves current countdown) or `reset` (resets countdown to `period`) on merged or at-limit reapply.
- `onExpire`: `all` (default, expires every stack at once) or `one` (drops one stack and resets duration to `steps` until the last stack expires).

When `stacking` is omitted, each `Apply` adds an independent copy (matching version 1 behavior); `Refresh(source, effect)` replaces every modifier and effect from `source` in one atomic recompute.

### Per-step order and suppression

`Sheet.Step` advances every timed modifier and gameplay effect in one documented order:

1. **Expire**: decrement remaining steps. A periodic tick due on the expiry step fires (when not suppressed and `ongoing` holds) before the effect expires or drops one stack (`onExpire: one`), so a 300-step poison with a 60-step period deals exactly 5 ticks.
2. **Evaluate `ongoing`**: suppress effects whose `ongoing` tag query became false (detaching modifiers, removing `grantTags` and immunity, and holding the period while duration keeps counting down) and resume suppressed effects whose `ongoing` query became true (setting the next tick a full `period` away so toggling a requirement cannot farm ticks).
3. **Tick periods**: advance remaining active non-suppressed periodic effects and apply scaled modifiers to stat base values.
4. **Recompute**: flush dirty stats in definition order (`OnChange`), then deliver queued effect hooks and `OnEffect` events.

### Tags, hooks, events, cues and snapshots

- **Tags**: `Sheet.AddTag`, `Sheet.RemoveTag`, `Sheet.HasTag` and `Sheet.ActiveTags` manage explicit and effect-granted tags with hierarchical matching (`status.debuff.poison` matches `status.debuff`). Bind `Sheet.Tags` to a `*tags.Container` to mirror all sheet tags and active `grantTags` into a shared [tags](tags.md) container.
- **Events**: `Sheet.OnEffect` receives `EffectEvent` values for `EventEffectApplied`, `EventEffectTicked`, `EventEffectStacked`, `EventEffectRefreshed`, `EventEffectSuppressed`, `EventEffectResumed`, `EventEffectExpired` and `EventEffectRefused`.
- **Go hooks**: keep the YAML schema small and attach custom Go behavior per effect name with `Sheet.SetEffectHook(effectName, fn)`.
- **Cues and rollback**: `EffectEvent.CueEvents(target)` produces [`cues.Event`](cues.md) values keyed by `(effect handle, step)` so rollback re-simulation does not replay one-shot hit flashes; call `player.Reconcile(sheet.ActiveCues(target), sheet.Steps())` after rollback to keep active loops playing without restarting.
- **Snapshots**: `Sheet.Snapshot` and `Sheet.Restore` (and `Sheet.SavePart` for `save.Game`) capture bases, standalone modifiers, active effects (handles, stacks, remaining steps, period timers, tick counts, suppression), explicit tags, counters and `Sheet.Random` state.

## Change notifications

`OnChange` is called once for each stat whose value changed, after the change that caused it, in definition order:

```go
hero.OnChange = func(c stats.Change) {
	if c.Stat == "health" && c.New == 0 {
		die()
	}
}
```

A stat whose modifiers changed but whose value did not is not reported. `OnChange` may change the sheet itself, for example to keep one stat in step with another; those changes are recomputed and reported before the call that started them returns.

## Stats files

Stat definitions and effects are written in a versioned YAML file (`version: 1` or `version: 2`), so designers can tune numbers in review:

```yaml
version: 2
stats:
  - name: health
    base: 100
    min: 0
    max: 100
  - name: attack
    base: 12
  - name: speed
    base: 5
    min: 0
    max: 20
effects:
  - name: fireball-hit
    kind: instant
    tags:
      - element.fire
    modifiers:
      - stat: health
        op: add
        value: -25
  - name: poison
    kind: timed
    steps: 300
    period: 60
    chance: 0.75
    grantTags:
      - status.debuff.poison
    require:
      none:
        - status.dead
    ongoing:
      none:
        - status.cleanse
    stacking:
      limit: 3
      by: source
      onReapply: refresh
      period: keep
      onExpire: one
    modifiers:
      - stat: health
        op: add
        value: -5
  - name: fire-ward
    kind: timed
    steps: 180
    grantTags:
      - status.buff.fire-ward
    immuneTo:
      any:
        - element.fire
        - status.debuff.burn
```

```go
file, err := stats.Parse(data)
hero, err := file.NewSheet()
poison, _ := file.Effect("poison")
hero.Apply("spider", poison)
```

`Parse` loads both version 1 (with flat `immuneTo` lists) and version 2 (with full gameplay effect rules and tag queries), refusing unknown fields, unsupported versions, trailing documents, duplicate or empty names, invalid tag names or queries, non-finite numbers, `min` above `max`, negative `steps` or `period`, invalid `kind`/`steps`/`period`/`tickOnApply`/`stacking`/`chance` combinations, unknown ops and modifiers on undefined stats. `Encode` writes fields in a fixed order with 2-space indentation so parsing and encoding reproduces an encoded file byte for byte.

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | int | Schema version, `1` or `2` |
| `stats[].name` | string | Unique stat name |
| `stats[].base` | number | Value before modifiers |
| `stats[].min`, `stats[].max` | number, optional | Bounds applied after modifiers and base mutations |
| `effects[].name` | string | Unique effect name |
| `effects[].kind` | `instant`, `timed` or `infinite`, optional | Duration policy (when omitted, `steps > 0` is timed and `0` is infinite) |
| `effects[].steps` | int, optional | Fixed steps a timed effect lasts (`> 0` for `timed`, `0` for `instant`/`infinite`) |
| `effects[].period` | int, optional | Fixed steps between periodic base-value ticks (`0` for non-periodic) |
| `effects[].tickOnApply` | bool, optional (v2) | Run one periodic tick immediately on apply (`period > 0` required) |
| `effects[].chance` | number in `[0, 1]`, optional (v2) | Probability rolled from `Sheet.Random` after immunity, require and stacking |
| `effects[].cue` | tag, optional (v2) | Gameplay cue tag (such as `cue.status.burning`) fired by `EffectEvent.CueEvents` and tracked in `Sheet.ActiveCues` |
| `effects[].tags` | list of tags, optional (v2) | Gameplay tags identifying the effect itself (matched by `immuneTo` and cues) |
| `effects[].grantTags` | list of tags, optional | Gameplay tags granted to the sheet while active and not suppressed |
| `effects[].require` | tag query, optional (v2) | `{all, any, none}` tag query checked once on apply |
| `effects[].ongoing` | tag query, optional (v2) | `{all, any, none}` tag query checked each step; false suppresses the effect |
| `effects[].immuneTo` | tag query (v2) or tag list (v1), optional | Incoming effects matching this query are refused while active |
| `effects[].stacking` | mapping, optional (v2) | `{limit, by, onReapply, atLimit, period, onExpire}` stacking rules |
| `effects[].modifiers[].stat` | string | A stat defined above |
| `effects[].modifiers[].op` | `add`, `mul` or `override` | How it changes the stat |
| `effects[].modifiers[].value` | number | The amount, factor or override value |
| `effects[].modifiers[].priority` | int, optional | Override priority, highest wins |
