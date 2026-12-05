# Agent Note: Seeded camera shake clips

Status: implemented

## Problem

Timeline camera clips could not layer deterministic impact or handheld shake over an existing 3D shot (#3252). Director impulses are stateful: `activeImpulse.advance` accumulates elapsed time and decayed power frame by frame, so `TimelinePlayer.Seek(t)` cannot reproduce them, and a headless renderer that poses each frame with `Seek` and no Director never sees them.

## Decision

`pkg/cutscene` has a 3D camera action `shake` with `posAmplitude`, `rotAmplitude` (degrees), `frequency`, `decay`, `strength` and `seed`. `TimelinePlayer.evalCamera3D` evaluates shake clips in a second pass after every pose clip, on all camera tracks, so track order never decides whether a shake survives and overlapping shakes add. Each clip's offset is a pure function of clip-local time: power is `strength - decay*local`, and the clip's easing fades the offset out as `1 - easing(u)` with `u = local / duration` computed in floating point. A shake clip is not a pose clip, contributes nothing outside `[start, end)`, and `blendOut` blends from the shaken pose.

`camera.SampleImpulse(profile, seed, elapsed, power, scale)` is the one noise sampler; `activeImpulse.sample` calls it with its own resolved profile, elapsed time and power, so Director impulses are unchanged bit for bit and the same seed shakes the same way in both paths. It uses the profile as given (no default substitution) because the cutscene side resolves its own defaults and supports an explicit `decay: 0`, which `ImpulseProfile.resolved` would replace.

When `TimelineTarget.Director` is set, the offset is multiplied by `Director.ImpulseScale()`, the same gain and reduced-motion factor Director impulses use, so accessibility settings apply to cutscene shake.

## Validation contract

`Parse` refuses pose fields on a shake clip, shake fields on every other camera action and on every other track kind (`hasShakeFields`, also folded into `has3DCameraFields` for 2D actions and non-camera tracks), `frequency <= 0`, negative `decay`, `strength` or amplitude components, and non-finite values in any shake field. Each refusal carries a `loaderr` path and hint.

## Alternatives considered

Director-only impulses were rejected because they are stateful and unreachable from text-authored timelines. Screen-space post effects were rejected because they do not move a 3D camera or produce parallax. Using `easing(u)` directly as the envelope (a ramp up) was rejected: with the default `linear` easing the shake would start at zero and peak as the clip ends, which reads as the opposite of an impact; fading out with `1 - easing(u)` makes `linear` an even fade, `easeOut` a smooth tail and `hold` full strength until the clip ends.

## Consequences

Shake offsets are a world-space position offset and a local pitch, yaw and roll after the base rotation. The envelope and the linear decay both lower the strength, so a clip with the default decay of 2.5 per second and a long duration reaches zero before its end; authors set `decay: 0` to rely on the easing alone. `SampleImpulse` is exported API in `pkg/camera`, and `Director.ImpulseScale` is a new public accessor. 2D camera tracks do not support `shake`.
