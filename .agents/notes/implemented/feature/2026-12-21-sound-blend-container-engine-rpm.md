# Agent Note: Parameter-driven sound blend container and vehicle3d engine RPM

Status: implemented

## Problem

Vehicle engine sound is a set of seamless loops recorded or synthesized at fixed RPM steps: the game crossfades the two loops whose RPM brackets the engine's, pitches each by `rpm / loopRpm`, and crossfades on-load and off-load sets by throttle. `pkg/sound` only crossfaded beat-synced music stems (`InteractiveMusic`), `ResamplePitch` and `PitchShift` were offline, and `pkg/vehicle3d` reported speed but no RPM or gear. Kiln's `kiln enginesound` (nsgo-dev/headless-kiln#2541) writes such loop sets with a `<name>.engine.yaml` manifest of its own because NSGo Game had no format for them (#4143).

## Decision

- `pkg/sound/blend.go` adds `Blend` (one or two `BlendSet`s of `BlendLayer`s), `BlendSource`, `Blend.Validate` (returning `*BlendFieldError` with a YAML field path) and `Mixer.Blend`, which returns a `*BlendContainer`. A layer is either a point at `Value` that crossfades with its neighbours, or plays over `Range` with `FadeIn` and `FadeOut` widths; a set never mixes the two. `Curve` is `equalPower` (default) or `linear`; `Pitch` plays each layer at `parameter / Value` held to `[BlendMinRate, BlendMaxRate]`, the `0.5..2` that `audio.Playback.SetRate` accepts. `SetParameter` holds the parameter to the range the layers cover; `SetCrossfade` fades `Sets[0]` to `Sets[1]`.
- Every layer is an `audio.Sound` playback with `Loop: true`, all started in one batch on one `audio.Now` time where `audio.CanSchedule` is true. Layers never start or stop as the parameter moves; volume and rate change through `audio.Playback`. `Play(fade)` and `Stop(fade)` fade the whole blend with `cx.Animate`. A silenced group pauses and resumes every playback in one batch, which keeps them in lockstep.
- `BlendContainer` registers in `Mixer.interactive` through the existing `interactiveEntry` closures, so `Mixer.apply`, bus ducking and `DebugSnapshot` treat it like `InteractiveMusic` and a binary that never calls `Mixer.Blend` links none of it.
- `pkg/resource` adds the built-in kind `soundBlend` (`SoundBlend`, `*.soundblend.yaml`), a mirror of `sound.Blend` whose `Validate` runs `sound.Blend.Validate` and maps `*BlendFieldError` to `*loaderr.Error`, plus project-relative source checks. It is in `resource.v1.json`, `Library.SoundBlend`, `Clone`, `Library.Reload`, `refs.Scan` (`FieldSoundBlendSource`, so `game check`, `game mv` and `game index` follow layer sources) and the editor's resource field filter.
- `resource.ParseKilnEngine(data, dir)` reads Kiln's version 1 engine manifest strictly and returns the `SoundBlend` it describes: off load as set 0 and on load as set 1 (crossfade = throttle), each loop at its exact `rpm` over `[minRpm, maxRpm]`, each crossfade as the neighbours' `fadeOut` and `fadeIn`, computed in the manifest's float64 and trimmed only by float32 rounding.
- `pkg/vehicle3d` adds an optional `Config.Engine` (`EngineConfig`: idle and redline RPM, gear ratios, reverse ratio, final drive, shift points, launch RPM, rev rate) and `Vehicle.RPM`, `Vehicle.Gear` and `Vehicle.Throttle`. The engine is a reporting model: it reads the drive wheels' `SpinSpeed` and the input, never changes a force, and is left out of `Checksum`; `Snapshot` carries `rpm`, `gear` and `load` as omitempty JSON fields under version 1.

## Invariants

- Moving the parameter or crossfade **must never** start, stop or restart a layer playback; only volume and rate change.
- `Blend.Validate` is the one validation of blend structure; `resource.SoundBlend.Validate` **must** delegate to it rather than restate the rules.
- The engine model **must not** feed back into `Vehicle.Step`'s forces, so existing tunings, ghosts and golden checksums keep their values with or without an `engine` block.
- `Vehicle.RPM` moves at most `revRate` per second and `Vehicle.Throttle` at most 10 per second, so a blend container fed them each step has no volume steps.

## Alternatives considered

### Extend InteractiveMusic with a continuous parameter

Strongest argument: it already plays lockstep stems with per-stem volumes and handles pause, ducking and bus effects. Rejected because its whole model is clips, transitions and a beat clock; a blend container has none of those and needs per-layer playback rates, which `InteractiveMusic` never sets.

### Stream long layers through audio.Player when they exceed SoundLimits

Strongest argument: `InteractiveMusic` falls back this way, so long wind or rain loops would play without raising `audio.SetSoundLimits`. Rejected for now because `audio.Player` cannot start on a shared `StartAt`, so the layers would drift out of lockstep, and it would bring the autoplay-blocked path with it. A layer that cannot load reports a `*BlendError` naming the source; the docs point to `audio.SetSoundLimits`.

### Smooth parameter changes inside the container

Strongest argument: a game feeding a jumpy parameter would still be click-free. Rejected because it needs a per-frame tick the container otherwise does not have and hides latency the game cannot see; the smoothing lives in the sources instead (`revRate` and the throttle slew in `vehicle3d`).

### Drive the car's force from the gearbox

Strongest argument: a real gear model would make acceleration depend on gear and RPM. Rejected because it would change every existing tuning, ghost and determinism golden; the engine only reports, and the drive force stays `engineForce` fading to zero at `maxSpeed`.

### Keep Kiln's manifest as the format and only add a player

Strongest argument: no new resource kind. Rejected because Kiln's manifest has no `type` header, no schema and fields that only a synthesizer needs (frames, cycles, firings); the issue asks for an NSGo Game format with a schema, so the manifest is read directly by `ParseKilnEngine` and can be written once as `soundBlend` with `resource.Encode`.

## Consequences

- Benefit: an RPM loop set from Kiln, or any hand-made parameter sheet (wind by speed, rain by intensity), plays with one `Mixer.Blend` call and two setters per frame, click-free because nothing starts or stops while it plays.
- Benefit: `soundBlend` files are schema-validated, round-trip through `resource.Encode`, and their sources are followed by `game check` and `game mv`.
- Cost: every layer of both sets holds a voice for as long as the blend plays, even at volume 0; a two-load set of 8 loops takes 16 of the 32 default playbacks.
- Cost: pitched layers are held to `0.5..2`, so a sparse loop set plays some RPMs at the wrong pitch rather than failing; the author must keep steps dense enough.
- Cost: set names `on` and `off` are YAML 1.1 booleans, so `resource.Encode` writes them quoted.
