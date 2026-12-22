# Agent Note: Bullet pattern sweeps, speed curves and split sub-patterns

Status: implemented

## Problem

`pkg/bullets` patterns turned every shot by a constant `Spin`, started every bullet of a shot at `Speed`, and had no way for a bullet to start another pattern (#4150). A back-and-forth sweep had to be written as one ring pattern per phase, a rose-curve flower as one ring per petal sample, and a shell that bursts into a ring could not be written at all. Kiln's `kiln bullets` presets produced dozens of patterns for one visual idea, and games kept that many emitters in step.

## Decision

All three additions are optional fields of schema version 1; zero values keep the old behaviour and files without them encode byte for byte as before.

- **`sweep`, `sweepPeriod`**: a shot fired `t = shot × interval` after the pattern's first shot turns by `sweep × sin(2π t / sweepPeriod)` on top of `angle + shot × spin`. `t` counts from the first shot, not from the emitter's start, so the first shot always fires at `angle` whatever the `delay`. `sweepWave` (`pkg/bullets/emitter.go`) reduces `shot × interval` modulo the period with `bits.Mul64` / `bits.Rem64` in whole nanoseconds, so the phase never overflows or loses precision on an endless pattern. The two fields must be set together.
- **`speedCurve`**: bullet `i` of a shot starts at `speed × speedCurve[i % len(speedCurve)]`, then gets `speedJitter`. Index sampling with wrap-around is exact and needs no interpolation rule: a curve as long as `count` gives each bullet of an aimed fan its own speed, and a shorter curve repeats around a ring, so 40 bullets with 8 multipliers make a five-petalled flower. The curve draws no random numbers, so adding it does not shift any jitter.
- **`then: {pattern, after}`**: a bullet splits when its `Age` reaches `after`, or its `lifetime` when `after` is 0. The bullet is moved only up to that instant, removed, and the named pattern starts at that spot turned to the bullet's heading; it runs its whole schedule (`delay`, `shots`, `interval`), so a target must have `shots > 0`. A bullet fired later than its split age, as after a long emitter step, is placed at its split point with its full age, so the next `Field.Update` splits it there instead of where it would have flown on to. `File.Validate` refuses unknown names, unlimited targets and cycles (following the single `then` link from each pattern), reporting at `patterns[i].then.pattern` so `loaderr.Locate` gives the line.

### Runtime ownership of sub-patterns

The `Field` owns the sub-pattern emitters, not the emitter that fired the parent bullet. `Field.Update` collects splits while it moves bullets, fires the sub-patterns already running, then launches the new ones with the time left in the step (`Emitter.launch` fires a shot due exactly at the split in the same step), and recycles finished sub-emitters through a free list with `random.Stream.SetSeed`, so a steady stream of splits allocates nothing. `Field.Clear` stops them; bullets removed by bounds, `RemoveFunc` or `Clear` never split.

An `Emitter` holds a `plan`: its pattern copy, the sprite, and the resolved `plan` of its `then` target with the split age. `File.NewEmitter(field, name, seed)` builds the plan tree from the file and checks every sub-pattern's frame up front; the function `NewEmitter` keeps its signature and refuses a pattern with a `then`, because a lone `*Pattern` cannot name its file.

### Determinism

Each bullet of a splitting pattern draws one `Uint64` from its emitter's stream when it is fired (after its angle and speed jitter, and whether or not the field's `Limit` lets it spawn) and carries it as the seed of its sub-pattern's stream. Children therefore depend only on the parent emitter's seed and shot sequence and `Emitter.Reset` replays them.

## Alternatives considered

### Sub-emitters owned by the parent `Emitter`

Keeping children in the emitter that fired the parent bullet keeps the field ignorant of emitters. But a game drops or stops an enemy's emitter when the enemy dies while its shells are still in flight, and those shells would then silently never burst, and the field would need a back-pointer to the emitter to report splits. The field already owns the bullets' lifetime, so it owns what their death starts.

### Fire a single shot of the target pattern

Reading "fires once" as one shot needs no sub-emitter state at all. It ignores the target's `shots`, `delay` and `interval`, which would silently mean nothing on a pattern used as a `then` target, and cannot express a shell that bursts twice. Running the target's own schedule covers the one-shot case with `shots: 1`.

### Draw the child seed from the parent stream at split time

Drawing in `Field.Update` interleaves the draws with the emitter's own jitter draws by update order and needs a pointer from each bullet back to its emitter's stream. Drawing at fire time costs one `Uint64` per splitting bullet and keeps every child a function of the parent's shot alone.

### `speedCurve` stretched over `count` with interpolation

Sampling the curve at `i / count` keeps a shape when `count` changes, but needs an interpolation and wrap rule that differs between rings and aimed fans, and a flower with k petals would still need its curve written k times. Index sampling with repetition is exact and shorter for both staple cases.

## Consequences

- One pattern now expresses sprinklers, rose flowers and split shells; Kiln presets can collapse their many ring patterns into one.
- `Pattern` holds a slice and a pointer, so it is no longer comparable with `==`; `Emitter.Pattern` returns a deep copy, which allocates only when the pattern has a `speedCurve` or `then`.
- `Bullet` grows by a plan pointer, a split age and a seed, and `Field.Update` checks one pointer per bullet.
- A `then` pattern cannot go through `NewEmitter`; games that look patterns up with `File.Pattern` and call `NewEmitter` switch to `File.NewEmitter` for those patterns.
- A split fanning thousands of bullets into thousands of sub-patterns is bounded only by the field's `Limit`, as any pattern is; each launch fires at most `MaxCount` bullets' worth of shots per step, like `Emitter.Update`.
- Tests: `pkg/bullets/split_test.go` checks the sine within 1e-3°, the child ring's start at the parent's last position, chains, determinism with children, splitting only by time, the steady state without allocations, and load errors with lines for unknown names and cycles; `testdata/split.yaml` round-trips through the format conformance suite.
