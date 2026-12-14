// Package ability is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package ability runs gameplay abilities with costs, cooldowns, charges, cast and channel times, tag queries (requires, blockedBy, cancels), and gameplay effects applied to self or targets, activated by input actions and advanced one fixed gameloop.Loop step at a time.
//
// # Ability Sets
//
// A Set is a versioned YAML file (version 1 or 2) listing abilities. Parse decodes and validates one, refusing unknown fields, duplicate IDs and out-of-range values; Encode writes deterministic YAML that Parse reads back to an equal Set. Version 1 uses string conditions; version 2 replaces conditions with gameplay tag queries (requires, blockedBy, cancels), ability tags, and declared stats effects. Both versions allow optional game-specific numeric params on each Def without disabling strict unknown-field checks.
//
// # Casters
//
// A Caster runs one character's abilities. NewCaster turns every duration in a Set into whole steps at the loop's rate, rounding up, and Caster.Update advances cooldowns, recharges and the active cast or channel by exactly one step, then activates abilities whose input actions were pressed. Because every timer counts whole steps, the same inputs on the same steps give the same events on the same steps on every machine, and Snapshot and Restore carry that state through save slots, rollback and replays.
//
// Costs are paid through a Resources (a Pool, or an adapter over the game's own stats), version 1 conditions through a Condition function, version 2 tag queries through Caster.Sheet and Caster.Tags, and declared effects are applied through Caster.TryActivateOn and Caster.Effects when a cast completes.
package ability
