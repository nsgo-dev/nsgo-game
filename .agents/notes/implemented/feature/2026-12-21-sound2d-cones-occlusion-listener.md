# Agent Note: 2D positional audio cones, rolloff/panning controls, occlusion, and declarative audio_listener2d

Status: implemented

## Problem

`pkg/sound/positional.go` and `pkg/sceneformat/sound.go` implemented basic 2D distance rolloff, stereo panning, and Doppler math, but four gaps remained compared to 3D positional audio and Godot 4's `AudioStreamPlayer2D` / `AudioListener2D`:

1. `resource.Sound.Spatial.Cone` was wired into `SoundEmitter3D.Update` but silently ignored in 2D (`Spatial2DOptions` had no cone fields and `SoundEmitter2D.Update` never passed emitter forward or cone angles).
2. `Listener2D.Gain` and `Playback2D.recompute` passed a hardcoded `0` factor to `rolloffGain`, and neither `Listener2D` nor `Spatial2DOptions` exposed `PanningStrength` or per-source `PanWidth` to prevent harsh 100% hard-panning on off-screen 2D sounds.
3. `Playback2D` had no occlusion gain or low-pass hook, and `BuiltScene` had no 2D occlusion callback or helper adapter over `physics.World.Raycast` or `occluder2d`.
4. `BuiltScene.Update` copied `Camera.X/Y/Rotation` into `Listener2D` without computing frame-to-frame `Velocity`, so camera movement never triggered 2D Doppler, and there was no declarative `audio_listener2d` component for attaching the listener to a player or cutscene node.

This builds directly on [live 2D/3D pan, Doppler, distance low-pass, scene emitters and sound zones](2026-12-02-sound-emitters-pan-doppler-zones-1402.md) and complements [3D acoustic propagation](2026-12-21-sound-3d-acoustic-propagation.md).

## Decision

Extend `pkg/sound` and `pkg/sceneformat` with strictly additive Stable APIs, strict schema validation, and zero new third-party dependencies:

1. **2D spatialization parity in `pkg/sound/positional.go`**:
   - Add `RolloffFactor`, `HasPanningStrength`, and `PanningStrength` to `Listener2D`, and add `RolloffFactor`, `PanWidth`, `HasPanningStrength`, `PanningStrength`, `SourceForward`, `InnerConeAngle`, `OuterConeAngle`, and `OuterGain` to `Spatial2DOptions`.
   - Expose `Spatial2D`, `Spatialize2D`, `(Listener2D).Spatialize`, and `(Listener2D).VoiceWithOptions` sharing `sourceConeGain2D` and `effectiveAttenuation` with `Playback2D.recompute`.
   - Apply `PanningStrength` in `[0, 1]` *after* clamping `x / panWidth` to `[-1, 1]` so off-screen sources cap at `±PanningStrength` instead of hard-panning to `±1`.
   - Zero-value `Listener2D{}` keeps default `PanningStrength = 1`; positive finite `PanningStrength` takes effect directly, and `HasPanningStrength: true` with `PanningStrength: 0` explicitly selects centered mono panning.
   - Add `(*Playback2D).SetOcclusion(factor, cutoffHz float32)`, `Occlusion()`, `OcclusionCutoffHz()`, `(*Playback2D).Update(...)`, and initial `Spatial2DOptions.Occlusion` / `OcclusionCutoffHz`, clamping `factor` to `[0, 1]` (`0` clear, `1` fully occluded), scaling gain by `1 - factor`, combining `DistanceCutoffHz` with `cutoffHz` via `minPositiveCutoff` from sample 0 (avoiding unoccluded start pops, attenuating initial caption loudness, rejecting fully occluded non-looping one-shots while keeping looping voices admitted muted), and applying live updates through `p.playback.SetCutoffHz`.

2. **2D emitter wiring and occlusion adapters in `pkg/sceneformat`**:
   - Add `SoundConeDoc` and optional `Rolloff`, `RolloffFactor`, `PanWidth`, `PanningStrength *float32`, and `Cone *SoundConeDoc` to `SoundEmitterDoc` (with deep `Clone()` wired into `resolve.go` and `merge.go`), plus matching fields on `components.sound`.
   - Wire `SoundEmitter2D.Update` to propagate effective cone, rolloff, and panning overrides (deriving `SourceForward` from `BuiltObject.World.TransformVector(math2d.V2(1, 0))` with zero-scale rotation fallback).
   - Add `BuiltScene.SoundOcclusion2D func(listenerPos, sourcePos core.Point) (factor, cutoffHz float32)` evaluated in `BuiltScene.UpdateSounds` (skipping emitters with `disableOcclusion: true`), alongside `PhysicsSoundOcclusion2D` (backed by `physics.World.RaycastLayer`) and `Lights2DSoundOcclusion2D` (backed by `BuiltScene.Lights2D.Occluders` from `occluder2d` components).

3. **Declarative `audio_listener2d` component and automatic velocity tracking**:
   - Register the built-in `"audio_listener2d"` component (`current`, `near`, `far`, `rolloff`, `rolloffFactor`, `panWidth`, `panningStrength`, `dopplerScale`, `speedOfSound`) in `pkg/sceneformat/sound.go`, `schema.go`, `parameters.go`, and `tools/gameschema/main.go` so `scene.v{1,2,3,4}.json` validate it and `Parse` / `ParseWith` enforce strict unknown-field, enum, range, and `near <= far` rules with exact line/column diagnostics.
   - Collect `BuiltScene.AudioListeners2D` (and `BuiltObject.AudioListener2D`) in `Build` and `Instantiate`, clean up in `FlushFree`, and expose `ActiveAudioListener2D()` and `SetCurrentAudioListener2D(objectID)`.
   - Compute frame-to-frame `Listener2D.Velocity` automatically in `BuiltScene.resolveListener2D(dt)` for both active `audio_listener2d` objects and `BuiltScene.Camera` fallback, snapshotting and restoring pre-component baseline `Listener2D` settings when falling back to `Camera`, tracking the active listener identity, and resetting velocity to `(0, 0)` on the first frame, on listener switches, on `dt <= 0`, and on non-finite positions to prevent Doppler teleport spikes.

## Alternatives considered

### Use a pointer `*float32` for `Listener2D.PanningStrength` and `Spatial2DOptions.PanningStrength`

Strongest argument: a pointer makes "unset" (`nil`) vs explicit `0` unmistakable at the type level without a companion boolean field.

Rejected because `Listener2D` and `Spatial2DOptions` are value types copied on every `SetListener2D` / `SetOptions` call and benchmarked at zero allocations (`BenchmarkListener2DVoice`). A `HasPanningStrength bool` companion matches the existing `HasRolloff bool` pattern in `Spatial2DOptions` / `Spatial3DOptions` and `HasPriority bool` in `PlayOptions`, while also treating positive `PanningStrength` as active without requiring callers to set the boolean. In scene YAML (`SoundEmitterDoc`), `*float32` *is* used (matching `SoundPortalDoc.Openness`) so YAML omitempty round-trips omitted vs explicit `0` losslessly.

### Multiply `x / panWidth` by `PanningStrength` before clamping to `[-1, 1]`

Strongest argument: equivalent to scaling `PanWidth` by `1 / PanningStrength`.

Rejected because multiplying before clamping still saturates to `±1.0` for any off-screen sound beyond `PanWidth / PanningStrength`, failing to eliminate harsh 100% hard-panning on off-screen 2D emitters. Clamping first and then multiplying by `PanningStrength` caps pan cleanly within `[-PanningStrength, +PanningStrength]`.

### Add a separate `AudioOccluder2D` interface in `pkg/sound` mirroring 3D `AcousticEngine`

Strongest argument: allows time-smoothed multi-ray occlusion directly inside `pkg/sound.Mixer`.

Rejected because 2D scenes typically have simpler single-segment wall checks against either `physics.World` or `lights2d.Scene` occluders, and keeping `Playback2D.SetOcclusion(factor, cutoffHz)` as a lightweight direct hook lets games supply custom smoothing, tilemap checks, physics raycasts, or `occluder2d` checks via `BuiltScene.SoundOcclusion2D` without coupling `pkg/sound` to `pkg/physics` or `pkg/lights2d`.

## Consequences

- **Benefit**: 2D scenes gain directional cones (honoring `.sound.yaml` and object rotation), configurable rolloff steepness, soft off-screen panning caps, live 2D wall occlusion with software low-pass muffling, declarative `audio_listener2d` placement, and automatic camera/listener Doppler velocity tracking with zero teleport spikes.
- **Benefit**: All additions are strictly backwards-compatible on Stable `pkg/sound` and `pkg/sceneformat` with zero new dependencies and deterministic YAML round-trips across `scene.v{1,2,3,4}.json`.
- **Cost**: `Playback2D.SetOcclusion` applies its gain and cutoff instantaneously; callers wanting smooth transitions across wall edges in 2D interpolate `factor` / `cutoffHz` in their `SoundOcclusion2D` callback.
- **Cost**: Live low-pass muffling from `Playback2D.SetOcclusion` requires real-time software mixing (`Mixer.EnableSoftwareOutput` / `NewRealtimeMixer`); platform hardware playbacks still apply the occlusion gain attenuation.

## Verification

- `pkg/sound/positional_test.go`: verifies `RolloffFactor`, `PanningStrength` (default `1`, fractional cap, explicit `0`), per-source `PanWidth`, 2D cone attenuation and invalid-input guards, live `Playback2D.SetOptions` cone rotation, and `Playback2D.SetOcclusion` live low-pass filtering on `NewRealtimeMixer`.
- `pkg/sceneformat/sound_test.go`: verifies 2D cone/rolloff/panning propagation from `.sound.yaml` and `SoundEmitterDoc`, `PhysicsSoundOcclusion2D` and `Lights2DSoundOcclusion2D` adapters, `audio_listener2d` strict validation with exact line/column diagnostics and YAML round-trip, `current: true` selection, camera fallback, and automatic `Listener2D.Velocity` Doppler without first-frame or listener-switch spikes.
- Verified with `gofmt`, `go tool nsgo check`, `go tool nsgo test -- -race`, `staticcheck`, `tools/gameschema -check`, `tools/gameschema` tests, `tools/changelog check`, `internal/repocheck`, and the DeepSeek note verification scripts.
