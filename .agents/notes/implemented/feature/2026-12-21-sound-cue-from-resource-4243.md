# Agent Note: Sound resource cues and the shared voice limit

Status: implemented

## Problem

A `.sound.yaml` file's `limit` reached the mixer as each variant's `Effect.Limit`, so a sound with four variants and `limit: 4` could play sixteen voices. The only code that turned a `resource.Sound` into a `sound.Cue` was private to the animation clip player, so every game repeated the mapping of mode, weights, ranges, bus and limit, and that code seeded every cue with 1, so every run played the same variant order.

## Decision

- `limit` in a sound file caps the whole sound. `sound.CueOptions.Limit` gives a cue a voice pool its clip effects share: `Effect.playInternal` adds the pool's oldest live playbacks to the planned victims after its own per-effect `Limit` check, so the limit holds however a variant is started (`Cue.Play` and its positional forms, or `Effect.Play*` directly, as scene emitters and animation clips do). The pool steals the oldest, as `Effect.Limit` does, so the newest voices are heard. Each effect's own `Limit` still applies, so per-variant limits stay available from Go through `Mixer.Cue`'s `limit` argument.
- An effect belongs to at most one pool, the last cue with a `Limit` that took it through `NewCue`, `Mixer.Cue`, `Cue.SetEffect` or `Cue.JoinLimit`. Only playbacks on the effect's own mixer count.
- `resource.Sound` owns the mapping: `CueOptions` (clips named by source, an omitted weight counting as 1, ranges, mode, caption, limit), `CueSeed`, `NewCue(seed)` and `LoadCue(mixer, open, seed, done)`. `sound` cannot import `resource` (the dependency runs the other way), so the loader is a `resource` method rather than `sound.CueFromResource`.
- `mode: sequential` maps to `CueOptions.Sequential`, which the cue now implements, instead of the animation player overriding the picked index.
- A seed of 0 means "not given": the caller's seed wins, then the file's new `seed` field, then a fresh `math/rand/v2` seed, so cues built without either differ per instance and per run, and a file or caller that needs replays gets them.
- `LoadCue` loads every variant eagerly and hands `done` a complete cue that owns its effects (`Cue.Close`). The animation clip player keeps loading each variant lazily on its first trigger, and trimmed offset copies on theirs, because it must not load audio a clip never plays; it builds its cue with `Sound.NewCue(0)`, attaches variants with `Cue.SetEffect` and trimmed copies with `Cue.JoinLimit`, and loads them with no per-variant limit. A plain audio file referenced by a sound key plays as a one-variant sound with no limit, as before.

## Alternatives considered

- A hidden concurrency group per cue with `Max: limit`, as the issue suggested. It reuses existing machinery, but an `Effect` holds one `Concurrency` name, so a sound could not also sit in a game-defined group, a `PlayOptions.Concurrency` override would silently bypass the limit, and every cue would leave a generated group registered on the mixer with nothing to remove it.
- Enforcing the limit only in `Cue.Play*`. Scene emitters and the animation player pick through the cue but start the variant's effect directly, so the limit would not hold where sound files are played most.
- Making `LoadCue` lazy, loading a variant on its first pick. The first play of each variant would be dropped or need a pending queue inside `sound.Cue`, which the animation player already keeps for its own offset handling.

## Consequences

- Sound files play as their `limit` reads, and games play one with a single call; the animation player shares the same mapping instead of a private copy.
- Unseeded cues are no longer reproducible across runs. A game that recorded replays relying on the old fixed order must set `seed` in the file or pass one.
- The shared limit adds a pass over the pool's effects to every play of a pooled effect; pools are a cue's few variants, so the cost stays small.
- `Cue.Close` closes clip effects and the sounds they wrap, which is only right for a cue that owns them, such as one `LoadCue` built; cues over caller-owned effects must not call it.
- Testing: `pkg/sound/cue_limit_test.go`, `pkg/resource/sound_cue_test.go` and `pkg/animclip/sound_limit_test.go` play bursts through `nsgotest` and assert no more than `limit` voices play at once, and that unseeded cues pick different sequences.

Follows [Sound resource format](../architecture/2026-11-29-sound-resources-1401.md), whose runtime cue loading follow-up this is.
