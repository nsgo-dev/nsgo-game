# Agent Note: 2D root-motion extraction, capture/baseline tracks, and per-key SoundKey controls

Status: implemented

## Problem

`animclip.Player` always wrote absolute keyed `x`, `y`, and `rotation` values directly onto bound 2D targets, clips could not capture a target's live runtime property value at play start to blend smoothly into key 0 or restore a pre-clip baseline on stop, and `resource.SoundKey` carried only `time` and `sound` with no per-key volume, pitch, or start offset controls (#4354). Related earlier notes cover [advanced animation tracks](../../implemented/architecture/2026-11-29-animation-advanced-tracks-1403.md) and the [animclip state machine runtime](../../implemented/feature/2026-12-21-animclip-statemachine-runtime.md).

## Decision

Extend `resource.Animation` (`version: 1`, all new fields optional so existing clips round-trip byte-for-byte) and `animclip.Player` / `animclip.StateMachine` without changing `animclip.Binder` or `NewPlayer` signatures:

- **2D root-motion delta extraction**:
  - `Player.WithRootMotion(target)` (paired with `ClearRootMotion`, `RootMotionTarget`, `ConsumeRootMotion`, and `PeekRootMotion`) suppresses direct writes to `x`, `y`, and `rotation` for the matching target while other properties (`scaleX`, `alpha`, `tint`, `sprite.frame`, component fields) and other targets keep applying normally.
  - Because `Player.Update` already splits each step at clip loop boundaries, each sub-step computes its exact `(startPos, endPos)` segment in playback order and accumulates `eval(endPos) - eval(startPos)` across forward, multi-cycle loop wrap, negative `Speed` reverse, reverse wrap, `extrapolate: pingPong`, and queued clip transitions without wrap or jump spikes. `Seek` and `Restart` move the timeline cursor without injecting a delta.
  - `StateMachine` exposes the same root-motion methods, suppressing `x`/`y`/`rotation` in `poseCompositor.flush`, integrating crossfade (`xfade`) weights analytically over each step so transitions ramp deltas smoothly, and mixing weighted phase-advance deltas in `blend1d`/`blend2d` blend spaces, nested sub-machines, and overlay layers.
- **Capture tracks and reset baseline**:
  - `resource.Track` gains `Capture bool` (`yaml:"capture,omitempty"`), allowed on numeric and color tracks and refused on discrete `frames` tracks.
  - `animclip.Getter` and `Player.WithGetter` supply live runtime reads for custom binders. Built-in binders (`BindScene`, `BindDoc`, `BindScreen`) automatically populate an unexported compile-time metadata hook on `Property` during `compileClip` so live getters, lossless frame/tint baseline snapshots (including untinted `""` and frames absent from `Track.Frames`), and `self` object ID matching for `WithRootMotion` work with zero signature changes.
  - When `Capture: true` and `key[0].Time > 0`, `Play` (first start), `Restart`, and `advanceQueue` snapshot the live value before posing `t = 0` and interpolate from it to key 0 using key 0's `interp` (including `smooth`, `step`, named eases, `bezier` with `key[0].In`, and color interpolation). Mid-clip `Pause`/`Play` does not re-capture; missing getters fall back to key 0; `key[0].Time == 0` applies key 0 immediately.
  - `Player.CaptureBaseline()` snapshots live runtime values for all tracks in the active clip and `Player.RestoreBaseline()` writes them back (`HasBaseline` reports snapshot presence).
- **Per-key SoundKey controls**:
  - `resource.SoundKey` gains `Volume *float32` (`>= 0`, pointer so explicit `volume: 0` round-trips while nil omits), `Pitch *float32` (`> 0`), and `Offset float32` (`>= 0` seconds). `resource.Clone` deep-clones the pointers, and `Animation.Validate` reports field-level `loaderr` errors for negative/non-finite `volume`, non-positive/non-finite `pitch`, and negative/non-finite `offset`.
  - `Player.playSoundEntry` multiplies cue volume and pitch by `key.Volume` and `key.Pitch`. Because `audio.Voice{Volume: 0}` means default full volume (`1`) in `nsgo/audio` and `pkg/sound`, explicit zero volume sets `Muted: true` and skips loading/playing silent voices.
  - Because `nsgo/audio`'s `SoundVoice` has no in-buffer start offset (`StartAt` is wall-clock scheduling), positive `key.Offset` trims in-memory 16-bit PCM WAV data via `sound.DecodeWAV` / `sound.EncodeWAV`, caches the trimmed `*sound.Effect` per `(variant, float32 bits of offset)` on `loadedSound` (released in `Player.Close`), skips playback when `offset >= duration`, and falls back to the untrimmed effect for non-WAV or URI-only sources.

## Alternatives considered

- **Changing `Binder` to return `(set, get, error)` or adding a `NewPlayerWithOptions` constructor**: Strongest argument is explicit typed getter wiring without an unexported metadata field on `Property`. Rejected because changing `Binder` breaks every existing caller and `apidiff`, while a separate constructor fragments the fluent `WithMixer`/`WithClips` pattern already established in `animclip`.
- **Implementing `SoundKey.Offset` by modifying `pkg/sound` or switching sound keys to `audio.Player`**: Strongest argument is streaming seek for non-WAV codecs (MP3/OGG). Rejected because `pkg/sound` is out of scope for this change and `audio.Player` requires a `*core.Scope` that `sound.Mixer` does not expose; WAV trimming works across both hardware `audio.Sound` and `Mixer`'s software output without expanding cross-package surface, and can be superseded once `nsgo/audio` adds start-offset support on `SoundVoice`.
- **Re-capturing `Capture: true` values on every loop wrap**: Strongest argument is dynamic re-blending when external code modifies a property mid-loop. Rejected because it breaks deterministic `Seek` parity and causes loop drift; re-capturing on `Restart()` matches Godot's `UPDATE_CAPTURE` semantics and keeps looping deterministic.

## Consequences

- **Benefits**: 2D character controllers resolve root-motion attacks/dodges against walls and slopes with exact step-size-independent deltas; UI transitions and hit reactions blend smoothly from arbitrary runtime states and restore cleanly on stop; timeline audio tweaks no longer require duplicating `.sound.yaml` files.
- **Costs**: `SoundKey.Offset > 0` decodes and re-encodes in-memory 16-bit PCM WAV buffers once per distinct `(variant, offset)` pair (cached and released by `Player.Close`) and falls back to offset 0 for compressed or URI-only sources. `Property` carries one unexported transient pointer field used only inside `compileClip` (`Property` was already non-comparable due to `Frames []string`).
