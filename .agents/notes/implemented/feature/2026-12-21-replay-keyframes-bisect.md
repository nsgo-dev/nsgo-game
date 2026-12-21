# Agent Note: Replay keyframes, desync bisection, and input schema remapping

Status: implemented

## Problem

Deterministic replays (`pkg/replay`) and headless state dumps (`pkg/statedump`) only supported forward-only playback from step 0 and end-of-run hash verification (see [Replay verification metadata](../architecture/2026-11-28-replay-verification-1656.md)):

1. Scrubbing or rewinding a 10,000+ tick recording required re-simulating from step 0 on every seek because `replay.Player` only exposed `Step()` and `Reset()`.
2. Recordings stored only a single end-of-run `result.state_hash`, so diagnosing a desync in a long match or rollback run offered no automated way to binary-search to the exact first diverged tick and produce a `statedump.Diff` of the first changed field.
3. Renaming an action or axis in a newer build broke archived `.replay.yaml` files because `Recording` provided no collision-checked input-schema remapping.

## Decision

We extend `pkg/replay`, `pkg/statedump`, and `internal/gamecli` while keeping the version 2 `.replay.yaml` format backward-compatible and preserving the acyclic dependency direction (`pkg/statedump` -> `pkg/replay`, never the reverse):

- **Optional periodic checkpoints in version 2 YAML**: `replay.Recording` adds an optional `Checkpoints []Checkpoint` (`step`, `state_hash`) serialized as one-line flow mappings under `checkpoints:` with `omitempty`, so recordings without checkpoints encode byte-for-byte identically to before. `Validate` requires checkpoint steps in `[0, TotalSteps]`, strictly increasing order, and non-empty hashes. `Recorder.SetCheckpointInterval(interval, hash)` captures hashes at the start of `Step()` before incrementing `totalSteps` (matching the completed step count `stepIdx`, since NSGo simulations call `ActionSource.Step()` before advancing state); `Recorder.RecordCheckpoint(hash)` records or updates the checkpoint at the current `TotalSteps`.
- **Generic keyframe-backed `SeekablePlayer[S any]`**: `NewSeekablePlayer` clones the recording, captures keyframe 0 immediately (storing both the simulation snapshot `S` and the internal `Player`'s full input state: `step`, `nextEvent`, `prevAction`, `currAction`, `currAxis`), and caches keyframes at every multiple of `interval` (`DefaultKeyframeInterval = 60` when `<= 0`). `Seek(target)` restores the nearest cached keyframe `<= target` whenever moving backward or crossing a newer cached keyframe, and steps forward in bounded steps (`<= interval`) while verifying the simulation advances `ActionSource` once per tick.
- **Layered `O(log N)` bisection**: `pkg/replay` provides hash-based `Bisect` (against `Checkpoints` and `Result["state_hash"]`), `BisectRuns` (two `HashSim` simulations across `[0, TotalSteps]`), and `BisectRecordings` (shared checkpoints of two recordings). `pkg/statedump` adds canonical `Hash(d *Dump)` (SHA-256 of `Encode(d)`), `Bisect(rec, makeRef, makeCand)` (binary-searching `[0, TotalSteps]` to return exact tick `K`, both `Dump`s, and `statedump.Diff`), and `BisectCheckpoints`.
- **CLI integration (`game replay -bisect`)**: Passing two `.replay.yaml` files compares their shared checkpoints directly via `replay.BisectRecordings` and exits 1 on desync. Passing a single `.replay.yaml` file or directories sets `NSGO_REPLAY_BISECT=1` (and `NSGO_REPLAY_BISECT_RECORDING` for a single file) when invoking `go tool nsgo test`.
- **Simultaneous non-mutating `Recording.Remap(actions, axes)`**: Clones the validated recording and translates header action/axis names in place by slot index so `StepEvent` indices stay untouched. Simultaneous evaluation allows swaps (`left <-> right`) and chain shifts (`a -> b`, `b -> c`), ignores unused keys, and rejects empty targets and target collisions.

## Alternatives considered

- **Bumping `replay.FormatVersion` to 3 for `checkpoints`**: Bumping the version would require migrating every existing `.replay.yaml` across projects and templates even when checkpoints are unused. Making `checkpoints` an optional, validated, `omitempty` key in version 2 preserves byte-identical compatibility for existing files while keeping strict `KnownFields(true)` rejection of typos.
- **Putting `statedump.Diff` bisection inside `pkg/replay`**: `pkg/statedump` already imports `pkg/replay`, so importing `pkg/statedump` from `pkg/replay` would introduce a circular dependency and force every `pkg/replay` consumer to link ECS/scene serialization. Splitting hash-level bisection in `pkg/replay` and dump/diff bisection in `pkg/statedump` keeps package boundaries clean.
- **Storing serialized `[]byte` snapshots only in `SeekablePlayer`**: Restricting `SeekablePlayer` to `[]byte` would force unnecessary marshal/unmarshal overhead for lightweight simulations. Using a generic `SeekablePlayer[S any]` supports both zero-copy value structs and serialized byte/YAML snapshots with one API.
- **Mutating `Recording` in place in `Remap`**: In-place mutation risks surprising callers that reuse a loaded `*Recording` across tests and violates the read-only convention of `Recording`'s existing methods (`Clone`, `Encode`, `Validate`). Returning a remapped clone keeps operations atomic and side-effect free.

## Consequences

- **Benefits**: Replay viewers and QA tools can scrub 10,000+ tick replays forward and backward in at most `KeyframeInterval` steps with identical input and simulation state; desyncs isolate to the exact tick and YAML field diff in `O(log N)` probes; older QA recordings keep working across input-name refactors without manual editing.
- **Costs**: `SeekablePlayer` holds `O(TotalSteps / interval)` snapshots in memory while open, and `Encode` falls back from the zero-reflection fast path to `yaml.v3` when `Checkpoints` is non-empty so arbitrary hash scalars (including digit-leading hex strings) always round-trip canonically. Bisection assumes monotonic desync persistence through the end of the recording (a transient divergence that later self-heals before the final step is not detected by binary search).

## Verification

Verified with `gofmt -l`, `go tool nsgo test ./pkg/replay/... ./pkg/statedump/... ./internal/gamecli/...` (including `-- -race` on `pkg/replay` and `pkg/statedump`), `staticcheck`, `internal/repocheck` (`TestNoPrivateFindings|TestStabilityTable|TestCLI|TestDocGoSamples`), `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, and the three agent-note verification scripts.
