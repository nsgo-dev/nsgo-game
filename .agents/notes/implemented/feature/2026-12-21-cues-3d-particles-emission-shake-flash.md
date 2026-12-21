# Agent Note: Cue 3D particles, windowed one-shot emission, shake units and flash composite

Status: implemented

## Problem

Cue files are meant to fire the same presentation in every game, and tools such as Kiln generate them and check them by firing every cue through `cuefx.Runner` (#4164). Four gaps made the same `cues.v1` file look different from game to game:

- `cuefx` loaded only 2D emitters, so a 3D effect (`.particles3d.yaml`, or an effect's `emitters3d`) could not be a cue's particles.
- A `once` cue zeroed a continuous emitter's rate and fired one burst of `round(rate * 0.15)`, so a short authored spray (sparks for 0.3 s) showed a fraction of its particles at once.
- `Shake.Amplitude` was "world units" with no statement of what a 3D camera reads, and no route into `camera.Director` impulses.
- `Flash` said it "tints" the sprite, without saying how a game composites the color, so no photosensitivity check could be stated.

This extends [ability cues](2026-11-28-ability-cues.md).

## Decision

- **3D particles by file kind.** `particles.file` keeps one field; `cuefx` loads `.particles3d.yaml` as one `particles.Emitter3D`, and an `.effect.yaml` yields its `emitters` as 2D emitters and its `emitters3d` as 3D emitters. 3D emitters spawn at `Config.ResolveAttach3D` plus the cue offset (x, y, z), the effect offset and the emitter's own `position`, the way `particles.EffectPlayer` places them, follow the attach point every `Update`, share the pool and `PoolStats` with 2D emitters, and are exposed through `Runner.ForEachEmitter3D` for the 3D scene to upload and draw. `Config.LoadParticles3D` is the 3D counterpart of `LoadParticles`; when either loader is set, `FS` is not read for particles.
- **Stated duration means windowed emission.** A `once` cue's emitter emits as authored (rate and bursts) for `particles.duration`, else the effect emitter's own `duration`, then only ages its particles. `Runner.Update` splits a step at the window's end (`Update` for the part inside, `Advance` for the rest), so a rate `r` over duration `d` emits exactly `r * d` particles whatever the frame step. With no stated duration the old one-shot behavior stays: bursts only, or one `round(rate * 0.15)` burst. `particles.duration` is refused on a cue that is not `once`.
- **Shake amplitude is a peak per-axis displacement**: points for a 2D camera, metres for a 3D camera. `ShakeOffset` already peaked at `Amplitude` per axis. `Config.Camera` routes each shake into `camera.Director.Impulse` with a translation-only profile (`PositionAmplitude` = amplitude on every axis, no rotation), `Decay = 1 / duration` at strength 1, and a seed hashed from the event, so the impulse ends exactly at `duration`, stays within `Amplitude`, replays identically, and honors the Director's gain and reduced-motion scale.
- **Flash composites as an sRGB lerp**: each channel moves toward `Color` by `alpha * Color.alpha`, the pixel's alpha is kept. This is what `sprite.Flash` already draws, so `Runner.SpriteFlash` returns a `sprite.Flash` with that strength and `FlashComposite` is the per-color reference a tool or a `FillRect` can use; a test pins `FlashComposite` against `sprite.Effect.Apply`.

## Alternatives considered

### A separate `particles3d` field on the cue

An explicit field would make the dimension visible in the cue file without opening the referenced file. It would also force a two-field choice for effects that hold both 2D and 3D emitters and duplicate the attach and offset fields. The file kind already says which it is (`game check` and the scene loaders use the same suffix), so the cue keeps one `file`.

### Emitting continuously for a default 0.15 s window when no duration is stated

This would turn every existing one-shot continuous emitter into a spray, changing how shipped cue files look. Keeping the old burst unless a duration is stated changes nothing for existing files and gives authors the opt-in the issue asks for.

### A `blend` field on `Flash`

A field choosing multiply, lerp or additive would let a game pick its look per cue. No consumer needs anything but the lerp today, and every extra mode multiplies what a photosensitivity checker has to model, so the format states the one composite `FlashState` and `sprite.Flash` already imply.

### Converting shake to a `camera.ImpulseSource` in the game through `OnShake`

Leaving the mapping to each game keeps `pkg/camera` out of `cuefx`'s imports, but it is exactly what made amplitudes mean different things in different games. `cuefx` already links client presentation packages, so it owns the mapping.

## Consequences

- One cue file now plays 2D and 3D effects, short sprays and shakes the same way in every game using `cuefx`, and a tool can check flashes and shakes in the format's own units.
- `cuefx` imports `pkg/camera` (and so `scene3d` and `render3d`); it remains a client-only package, and `pkg/cues` stays headless.
- `Runner.Draw` and `ForEachEmitter` still cover only 2D emitters; drawing 3D emitters is the 3D scene's job through `ForEachEmitter3D`.

## Verification

- `pkg/cues/cuefx/presentation_test.go`: `TestOnceCueEmitsRateTimesDuration` (2D, 3D, effect-emitter duration, cue override, legacy puff), `TestCueSpawns3DEffectAtAttachPoint`, `TestShakeRoutesThroughCameraImpulse`, `TestFlashComposite`.
- `pkg/cues`: parse, conformance and load-error tests for `particles.duration`; `pkg/tooling/assetcheck`: 3D cue particles and `emitters3d` effects are checked as 3D.
