# Agent Note: Versioned YAML Track Format for vehicle3d Checkpoints and Racing Lines

Status: implemented

## Problem

`pkg/vehicle3d` standardized versioned YAML file formats for vehicle tuning (`Config`) and lap recordings (`Ghost`), but had no document format for a track's checkpoint gates or AI racing line (#4457). Level tools such as `kiln raceline` had to emit tool-specific files, and games had to parse custom formats and reconstruct trigger bodies and AI waypoint lists in code.

## Decision

`pkg/vehicle3d` defines a versioned (`TrackVersion = 1`) plain-text YAML `Track` document (`pkg/vehicle3d/track.go`) with a published draft-07 JSON Schema at `https://nsgo.games/schemas/vehicle3d-track.v1.json` (`docs/public/schemas/vehicle3d-track.v1.json`):

- **Schema and fields**: `Track` holds `version` (`1`), optional `name`, optional default `laps` (`>= 1` when present in YAML; `0` in Go defaults to `1` in `NewRaceFromTrack`), `checkpoints` (2 to 256 `CheckpointGate` entries where index 0 is start/finish, each with `center`, `halfExtents`, optional `name`, and optional `[x, y, z, w]` `rotation` quaternion omitting to identity), and optional `racingLine` (up to 16384 `Waypoint` entries with `position` and optional `targetSpeed` in m/s).
- **Strict parsing and canonical round-tripping**: `ParseTrack` runs an unconditional YAML AST pre-pass (`validateTrackYAML`) before `yaml.v3` strict decoding (`KnownFields(true)`): it enforces single-document mapping input, resolves YAML aliases and merge keys (`<<`, single or sequence, direct keys over merged keys, earlier sources over later ones, cycle-guarded), checks `ShortTag() == "!!int"` on `version` and `laps` (refusing fractional numbers like `1.5` or `2.7`), verifies required non-null 3-element `checkpoints[].center`, `checkpoints[].halfExtents`, and `racingLine[].position` sequences plus optional non-null 4-element `checkpoints[].rotation` with exact `*loaderr.Error` field paths and line/column locations, and rejects explicit `laps: 0`/`null` and explicit `rotation: [0, 0, 0, 0]`/`null` so `ParseTrack` and the JSON Schema agree completely. `tools/gameschema` post-processes `CheckpointGate.halfExtents.items` to set `exclusiveMinimum: 0` (removing the float32 negative `minimum`) to match `Validate()`'s positive half-extent invariant. `EncodeTrack` and `(*Track).Encode` write deterministic 2-space YAML prefixed with `TrackSchemaComment` (`# yaml-language-server: $schema=...`) after normalizing `-0.0` via `internal/yamlzero`.
- **World and race instantiation**: `(*Track).AddToWorld(world)` constructs one static box trigger body per gate via `AddCheckpointAt` in track order, preserving `Tag = "checkpoint"`. `NewRaceFromTrack(world, track)` validates `world` and `track` before adding any bodies to `world` (preventing partial trigger leaks on invalid tracks), spawns triggers via `AddToWorld`, and constructs the `*Race` with `NewRace` using `track.Laps` (or `1` when `track.Laps == 0`).
- **Arm64 determinism**: Quaternion squared-length validation accumulates `float32(c * c)` so `pkg/vehicle3d` remains free of arm64 fused multiply-add contractions.

## Alternatives considered

- **Pointer fields (`*int` for `Laps`, `*[4]float32` for `Rotation`)**: Would distinguish omitted YAML keys from explicit zeros directly in the struct, at the cost of forcing Go callers authoring `Track` literals to allocate pointers for every optional lap count and rotated gate. Keeping value types on `Track`/`CheckpointGate` and inspecting the `yaml.Node` tree only when decoded values are zero keeps the Go API ergonomic while keeping `ParseTrack` and the JSON Schema in exact agreement.
- **Unexported wire struct for decoding**: Decoding into a separate private wire struct would leak the unexported type name in `yaml/v3` unknown-field error messages. Decoding directly into `Track` preserves public type names in diagnostics.
- **Returning `(*Race, []*physics3d.Body, error)` from `NewRaceFromTrack` or accepting `racers ...*Vehicle`**: `Race` already exports `Checkpoints []*physics3d.Body` and registers racers (with names and arbitrary `*physics3d.Body`) through `Race.AddRacer`, returning `*Racer`. Matching `NewRace`'s `(*Race, error)` return signature avoids redundant return values and keeps `Race` decoupled from `*Vehicle`.

## Consequences

- **Benefits**: Offline tools and level designers can author and validate track gates and AI racing lines in one canonical YAML format with editor schema completion, `formattest` conformance, `loaderr` line/column diagnostics, and one-call race instantiation via `NewRaceFromTrack`.
- **Costs**: `ParseTrack` runs an unconditional YAML AST pass before struct decoding to enforce merge-key-aware required fields, integer tags, array lengths, and explicit null/zero rejections; track files are loaded offline/at level load time and capped at 256 checkpoints and 16384 waypoints, so this overhead is negligible.
