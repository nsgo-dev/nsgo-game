---
title: ability
description: Abilities with costs, cooldowns, targeting, charges and combos.
group: UI & Gameplay
order: 66
---

`github.com/nsgo-dev/nsgo-game/pkg/ability` runs gameplay abilities: costs, cooldowns, charges, cast and channel times, tag queries (`requires`, `blockedBy`, `cancels`) and gameplay effects applied to self or targets, activated by [input](input.md) actions and advanced one fixed [`gameloop.Loop`](loop.md) step at a time.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/ability"
```

## Ability sets

Abilities are defined in a versioned YAML file (`version: 1` or `version: 2`). Version 2 replaces string `conditions` with gameplay [tags](tags.md) queries and lets abilities declare [`stats`](stats.md) effects to apply on activation; version 1 files continue to load unchanged:

```yaml
version: 2
abilities:
  - id: fireball
    name: ability.fireball
    action: cast
    costs:
      - resource: mana
        amount: 20
    cooldown: 2s
    castTime: 500ms
    tags: [ability.spell, ability.fire]
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff.stun
        - status.debuff.silence
    effects:
      - effect: burn
        to: target
      - effect: haste
        to: self
    params:
      basePower: 40
      scaling.int: 1.25
  - id: dash
    action: dash
    cooldown: 250ms
    charges: 3
    recharge: 4s
    tags: [ability.movement]
    blockedBy:
      any:
        - status.debuff.stun
    cancels:
      any:
        - ability.spell
  - id: drain
    action: drain
    trigger: hold
    costs:
      - resource: mana
        amount: 5
    cooldown: 6s
    channelTime: 3s
    tickInterval: 500ms
    tags: [ability.spell, ability.channel]
```

| Field | Meaning |
| --- | --- |
| `id` | Unique within the set: ASCII letters, digits, `_`, `-` and `.`, at most 64 bytes |
| `name` | Optional display name or localization key |
| `action` | The input action that activates it; empty means only code activates it with `TryActivate` or `TryActivateOn` |
| `trigger` | `press` (default) tries on the step the action is first pressed; `hold` tries on every step it is held and cancels the cast or channel when it is released |
| `costs` | Resources one use spends, each resource once, with a positive `amount` |
| `cooldown` | Shortest time between two uses, counted from the step a use takes effect; it applies even while charges remain |
| `charges` | Uses stored, 1 when omitted, at most 99; more than one needs a `recharge` |
| `recharge` | Time for one spent charge to come back; spent charges come back one after another |
| `castTime` | Time spent casting before the ability takes effect |
| `channelTime` | Time spent channeling after it takes effect |
| `tickInterval` | How often a channel ticks; needs a `channelTime` and must not exceed it |
| `conditions` | Version 1 only: names that must all hold to start and keep casting or channeling (`!name` negated); replaced by `requires` and `blockedBy` in version 2 |
| `tags` | Version 2: gameplay tags describing this ability while active, matched by other abilities' `blockedBy` and `cancels` queries |
| `requires` | Version 2: `{all, any, none}` tag query that must match the caster's tags to activate and continue casting or channeling |
| `blockedBy` | Version 2: `{all, any, none}` tag query that blocks activation (`ReasonBlocked`) and interrupts an active cast or channel when it matches |
| `cancels` | Version 2: `{all, any, none}` tag query matched against another active ability's `tags`; when it matches and this ability is not blocked, activating it cancels the active ability first |
| `effects` | Version 2: list of `{effect, to: self \| target}` stats effects applied when the cast completes |
| `cues` | Version 2: gameplay cue tags fired when the ability activates or while it casts or channels |
| `params` | Optional game-specific numeric tuning map (`string` to finite `float64`, at most 256 entries, key names up to 64 bytes of ASCII letters, digits, `_`, `-` and `.`); ignored by `Caster` mechanics and preserved through `Parse`, `Encode`, `Clone` and `Caster.Param`/`Params` |

Durations are Go duration strings (`500ms`, `1m30s`) from 0 to 24h. `ability.Parse` refuses unknown fields, duplicate keys and IDs, unsupported versions, version-mismatched fields (`conditions` in v2, or tag/effect fields in v1) and out-of-range values; `ability.Encode` writes the fields in a fixed order and durations in their canonical form (`1500ms` becomes `1.5s`), and `Parse` reads its output back to an equal `Set`.

## Caster

A `Caster` runs one character's abilities. Make it with the set and the loop's rate, wire its `Resources`, `Sheet`, `Effects` and `Source`, then call `Update` once per step after stepping the input:

```go
set, err := ability.Parse(abilityData)
if err != nil {
	return err
}
statsFile, err := stats.Parse(statsData)
if err != nil {
	return err
}
heroSheet, err := statsFile.NewSheet()
if err != nil {
	return err
}
hero, err := ability.NewCaster(set, 60) // the same Rate as gameloop.Loop
if err != nil {
	return err
}
hero.Resources = ability.Pool{"mana": 100, "stamina": 50}
hero.Sheet = heroSheet
hero.Effects = statsFile
hero.Source = "hero-1" // used for stacking by: source

hero.TryActivateOn("fireball", enemySheet)

loop := &gameloop.Loop{Rate: 60, Update: func(dt time.Duration) {
	actions.Step()
	hero.Update(actions)
	heroSheet.Step()
	enemySheet.Step()
}}
```

`Update` takes anything with `Pressed` and `JustPressed`, such as `*input.Actions`, a replay or a network input; `nil` advances timers without reading input. Code activates abilities with `TryActivate(id)` or `TryActivateOn(id, target)`, which returns `ReasonOK` or the reason it did not: `ReasonUnknown`, `ReasonBusy`, `ReasonCooldown`, `ReasonNoCharges`, `ReasonBlocked`, `ReasonCondition` or `ReasonCost`, checked in that order. `CanActivate(id)` returns the same reason without changing anything, for greying out a button.

At most one ability casts or channels at a time. Its life is:

1. Activation checks busy (allowing activation if `cancels` matches the currently active ability's `tags`), cooldown, charges, `blockedBy`, `conditions`/`requires` and costs. If it cancels an active ability, it sends `EventCanceled` for the previous ability before sending `EventStarted`.
2. The cast runs for `castTime`, nothing spent yet. A matching `blockedBy` interrupts it (`EventInterrupted` with `ReasonBlocked`), a failing condition or `requires` interrupts it (`ReasonCondition`), and `Cancel` stops it (`EventCanceled`), spending nothing.
3. When the cast completes, the costs and a charge are spent, the cooldown starts, declared `effects` are applied (`to: self` on `Caster.Sheet`, `to: target` on the sheet passed to `TryActivateOn`), and `EventActivated` is sent. A cost that is no longer affordable interrupts it with `ReasonCost` instead. An ability with no cast time does this on the step it is activated.
4. A channel then runs for `channelTime`, sending `EventChannelTick` every `tickInterval` and `EventChannelEnded` at the end. `blockedBy`, conditions/`requires`, `Cancel`, another ability's `cancels`, or releasing a `hold` action stop it early.

`EventCooldownEnded` and `EventChargeRestored` report timers finishing. `OnEvent` may call `TryActivate`, `TryActivateOn` or `Cancel`, for example to chain a follow-up when an ability takes effect; the events that causes follow the current one. Events that happened before a `Reset` or `Restore` called from `OnEvent` are still delivered, and when that call is made during `Update`, `Update` goes on to read input against the reset or restored state.

`Status(id)` reports charges, remaining cooldown and recharge, and the cast or channel progress in steps, and `Duration(steps)` converts them to game time for a cooldown bar. `Active()` reports the ability casting or channeling now. `Param(id, name)` and `Params(id)` read an ability's numeric `params` from the caster's isolated copy of the set (matching `Def.Param` and `Def.Clone`/`Set.Clone`).

### Costs, conditions and tags

`Resources` is an interface with `Amount` and `Spend`, so costs can draw on the game's own stats. `ability.Pool` is a ready map-based one. Every cost of a use is checked before any is spent. With a nil `Resources`, abilities with costs cannot be activated.

For version 1 sets, `Condition` evaluates string conditions (with a nil `Condition`, every condition is false). For version 2 sets, `requires` and `blockedBy` read active tags from `Caster.Sheet` (including active gameplay effect `grantTags`) and `Caster.Tags` (`*tags.Container`) with hierarchical parent matching (`status.debuff.stun` matches `status.debuff`), and `blockedBy` also checks the active ability's `tags` when evaluating a cancel.

## Determinism

`NewCaster` turns each duration into whole steps at its rate, rounding up, and every timer counts whole steps. At 60 Hz, `gameloop.Loop`'s `dt` is 16,666,666 ns, so summing it would take 121 steps to reach 2 s; a `Caster` puts a 2 s cooldown at exactly 120 steps. Within a step, `Update` advances every cooldown and recharge in set order, then the active cast or channel, then reads input, so an ability whose cooldown ends on a step can be used again on that same step. When several abilities share an action, they are tried in set order and the first that activates wins, which lets conditions or tag queries pick between them.

The same inputs on the same steps therefore give the same events on the same steps on every machine. `Snapshot` returns a `State` (step counts, JSON and YAML tags) for save slots, rollback and replays, and `Restore` puts it back, refusing a state from another set or rate (call `SetTarget` if restoring mid-cast with a target sheet). `Update` does not allocate.

## Cosmetic cues

Abilities and [`stats`](stats.md) effects stay free of rendering and audio code. Declare cue tags in version 2 ability sets (`cues: [cue.hit.fire]`) and stats effects (`cue: cue.status.burning`), map those tags to particles, sounds, camera shake, flashes and animations in a [cues](cues.md) file, and subscribe on the client with `cuefx.Runner.WatchCaster` / `WatchSheet` (or translate events manually via `Caster.CueEvents`, `Caster.ActiveCues` and `stats.EffectEvent.CueEvents`).
