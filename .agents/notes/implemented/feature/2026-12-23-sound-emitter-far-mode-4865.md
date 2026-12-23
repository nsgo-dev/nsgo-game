# Agent Note: Sound emitter farMode cull and clamp (#4865)

Status: implemented

## Problem

Scene sound emitters treated `far` exclusively as a culling distance: once a listener moved at or beyond `far`, `SoundEmitter2D` and `SoundEmitter3D` stopped playback and released the voice, and `pkg/sound`'s `rolloffGain` rescaled `RolloffInverse` and `RolloffExponential` to reach `0` at `far`. External tools such as Blender speakers, OpenAL (`AL_*_DISTANCE_CLAMPED`), and Web Audio treat maximum distance as a clamp where a distant source stays audible at the attenuation reached at `far`. Scene importers such as Kiln's `.blend` import could not represent that behavior without disabling `far` entirely.

## Decision

Add a `FarMode` enum (`FarModeCull` default zero value, `FarModeClamp`) to `pkg/sound` and a matching `farMode: cull | clamp` YAML field (defaulting to `cull` when omitted) to `sceneformat.SoundEmitterDoc` and the built-in `components.sound` schema.

- **Unrescaled clamped rolloff in `pkg/sound`**: `Listener2D`, `Listener3D`, `Spatial2DOptions`, and `Spatial3DOptions` carry `FarMode` (plus `HasFarMode` on options so an emitter can explicitly override a clamping listener back to `FarModeCull`, while `FarMode: FarModeClamp` alone overrides a default culling listener). When `FarMode == FarModeClamp`, `rolloffGainClamped` evaluates distance clamped to `[near, far]` using the unrescaled OpenAL/Web Audio curves:
  - `RolloffInverse`: `near / (near + factor*(dc - near))` (default `factor = 1`, falling back to linear when `near == 0`),
  - `RolloffExponential`: `(near / dc)^factor` (default `factor = 2`, falling back to `((far - dc) / far)^factor` when `near == 0`),
  - `RolloffLinear`: `1 - factor*(dc - near)/(far - near)` (default `factor = 1`, clamped to `[0, 1]`).
  `FarModeCull` continues to call the existing rescaled `rolloffGain` and returns `0` at and beyond `far`, keeping existing behavior identical. `acousticDistanceGain` in `pkg/sound/acoustics.go` forwards `farMode` so portal distance ratios match direct attenuation.
- **No culling beyond `far` in `pkg/sceneformat`**: `SoundEmitter2D.updateWithOcclusion` and `SoundEmitter3D.Update` resolve `farMode` against `listener.FarMode`, skip distance culling whenever the effective mode is `FarModeClamp` (still culling on `NaN` distance), and forward `HasFarMode`/`FarMode` in `Spatial2DOptions`/`Spatial3DOptions`.
- **Schema and validation**: `SoundEmitterDoc.FarMode` uses `schema:"enum=cull|clamp"`, `validateSound` and `SoundComponent()` reject any value outside `""`, `"cull"`, `"clamp"`, `Clone` and `Merge` copy `FarMode` as a value field, and `docs/public/schemas` is regenerated with `go run ./tools/gameschema`.

## Alternatives considered

- **Evaluate the existing rescaled `rolloffGain` at `d = far`**: rejected because `rolloffGain` explicitly rescales `RolloffInverse` and `RolloffExponential` to `0` at `far`, so clamping `d` to `far` on the rescaled curve would still yield silence (`0`) for every rolloff model.
- **Add a separate `minGain` floor instead of `farMode: clamp`**: rejected because Blender, OpenAL, and Web Audio derive the far-field volume directly from the distance model evaluated at `far` rather than an independent floor, and #4865 specifically specifies `farMode: cull | clamp`.

## Consequences

- **Benefits**: Scene emitters and direct `pkg/sound` callers can opt into OpenAL/Web Audio/Blender clamped far-distance playback across all rolloff models while preserving 100% backwards compatibility for `cull` (the zero/omitted default).
- **Costs**: Emitters configured with `farMode: clamp` retain an active mixer voice beyond `far` instead of freeing it, so authors should use `farMode: clamp` selectively when voice budgets are tight. `RolloffLinear` with default `rolloffFactor` (`1`) still reaches `0` at `far` per the standard linear clamped formula; keeping a non-zero linear floor requires `0 < rolloffFactor < 1`.
