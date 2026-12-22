# Agent Note: Day-night gradients key fog, sky, exposure and a moon

Status: implemented

## Problem

A `daynight.v1` stop held only the 2D ambient, one directional sun and the ambient intensity, and the parser refuses unknown keys, so a gradient could not say what most of a 3D time of day changes: fog color and density, the gradient sky's zenith and horizon, tone-mapping exposure, and a second light at night (#4160). Tools that bake a physical sky, such as Kiln's `daylight -format nsgo`, had the data and nowhere to put it; games wrote a second gradient beside the first, folded exposure into the light intensities (which stops matching once auto exposure is on), and faked moonlight by pointing the sun down at midnight. On the render side, a `scenemodel.Renderer` uploaded the sky cubemap once, and `PostTarget` and `Renderer.ClearColor` froze the exposure the scene was built with, so nothing could animate them even by hand.

## Decision

- **Format**: `DayNightStop` gains `fogColor`, `fogDensity`, `skyZenith`, `skyHorizon`, `exposure`, `moonColor`, `moonDirection` and `moonIntensity`, all optional, in that canonical order after `ambientIntensity`. Colors are CSS strings read by `core.ParseColor` (empty means unset); numbers and the direction are pointers so that an explicit 0 keys a value and an absent key does not. The format stays version 1: every existing file parses, encodes and samples exactly as before.
- **Each new field is its own track.** A stop that omits a field does not key it; `Sample` interpolates the field between the nearest stops that set it, wrapping across midnight (`trackSpan`), and sets a `Has*` flag on `DayNightSample` (`HasFogColor`, `HasFogDensity`, `HasSkyZenith`, `HasSkyHorizon`, `HasExposure`, `HasMoon`). A track keyed by one stop is constant. The existing sun and ambient fields keep their old every-stop interpolation untouched.
- **Interpolation matches `sunColor`**: colors are converted from sRGB to linear and then blended, the moon direction is normalized, blended and renormalized with a `(0, -1, 0)` fallback, and scalars blend linearly and clamp at 0. Exposure is the linear multiplier `render3d.ToneMapOptions.Exposure` uses, blended linearly like the light intensities.
- **The moon is all or nothing**: validation requires `moonDirection` and `moonIntensity` on at least one stop each when any moon field appears, and `moonColor` defaults to white. `HasMoon` therefore means a complete second directional light.
- **Adapters live in `daynight3d`**, as the [daynight3d split](../architecture/2026-12-20-gametime-daynight3d-4178.md) requires: `ApplyFog` writes only the keyed color and density and never the mode, `ApplyExposure` writes `Exposure` (auto exposure still multiplies it), `ApplySkyGradient` writes the keyed zenith and horizon into caller-owned colors, and `ApplyMoon` writes a directional light. `ApplyLightRig` puts the moon in `Directional[1]`, appending it only when the rig holds just the sun, so a rig reused every frame keeps two lights.
- **Scene runtime hooks are generic, not day-night specific**: `scenemodel.Environment.SetGradientSky(zenith, horizon)` re-bakes the gradient sky with the scene's own ground and rotation and replaces `SkyCubemap`; `Renderer.prepareFrame` compares `SkyCubemap` with the cubemap it last uploaded and rewrites the existing texture with the new `render3d.WriteCubemapHDR` (same size and mip count, so bind groups stay valid). `PostTarget.ToneMap`/`Resolve`/`ResolveTexture` and `Renderer.ClearColor` read `Environment.ToneMap.Exposure` at draw time, and `PostTarget.Execute`/`ExecuteInputs` copy it into the composer's tone map stage (`syncToneMapExposure`), which otherwise keeps the options `NewPostTarget` gave it. Fog already followed `Environment.Fog` each frame.
- **The documented recipe** (in `docs/public/{en,zh}/gametime.md` and `daynight3d.Example_scene`) applies a sample to `built.Environment`, calls `SetGradientSky`, then passes `built.LightRig()` through `ApplyLightRig` to `Renderer.Prepare`.

## Alternatives considered

- **Require every stop to carry every new field once any stop uses it** — simpler sampling and no `Has` flags per field. Rejected: hand-written gradients would have to repeat fog and moon values at stops that only exist to shape the sun, and a constant fog density would need a copy on every stop; per-track keys cost one bracket scan per track per sample.
- **A single `ApplyScene(sample, *scenemodel.Environment)` helper in `daynight3d`** — one call for games. Rejected for now because it makes `daynight3d` import `scenemodel`, which adds about twenty packages (font rasterization, CSG, proctex) to games that drive `render3d` directly; the recipe is five lines and the example keeps it compiled and tested.
- **Putting the day-night helper in `scenemodel`** — rejected: the scene runtime would depend on the game clock, the reverse of the layering the daynight3d split set up.
- **Re-uploading a new GPU cubemap and rebuilding the sky bind group on change** — works for any size, but allocates GPU memory every frame the sky moves. Writing into the existing texture costs nothing extra, and a gradient sky never changes size.
- **Interpolating exposure in EV (log2)** — perceptually smoother between distant stops, but it cannot represent exposure 0 and would make `exposure` behave unlike `intensity`; authors who want EV-shaped curves add stops.
- **Adding moon, fog and sky values to `DefaultDayNight`** — rejected because `ApplyLightRig` would start adding a second directional light, and fog and exposure would change, for every game that uses the default gradient today.

## Consequences

- **Benefits**: one `daynight.v1` file can carry Kiln's whole solar, sky, fog and exposure bake; a game animates fog, sky, exposure and moonlight without a second gradient, and exposure composes with auto exposure instead of being folded into intensities.
- **Costs**: `DayNightSample` grows fourteen fields; `SetGradientSky` allocates and bakes a 16-texel cubemap (about 18 KB) each time the colors change, and the renderer re-encodes and uploads it, so a game calling it every frame pays that each frame.
- **Limits**: image-based lighting keeps the sky the scene was built with, so a night scene with IBL still reflects the day sky unless the game lowers `IBLIntensity`. `ApplyLightRig` overwrites a scene's own second directional light with the moon; games that keep one call `ApplyMoon` on a light of their choice. `PrepareScene`, which reads lights from scene nodes, does not get the moon; the recipe uses `Prepare` with an explicit rig.

## Verification

- `pkg/gametime`: `TestDayNightEnvironmentTracks` (per-track interpolation across unkeyed stops and midnight, unit moon direction), `TestDayNightEnvironmentColorsInterpolateLikeSunColor`, `TestDayNightWithoutEnvironmentTracksSamplesUnchanged` (old fixture and `DefaultDayNight` report no tracks; adding tracks leaves sun and ambient identical), `TestDayNightSingleStopEnvironmentTracks`, the new `TestDayNightLoadErrors` cases, and the conformance run over `testdata/daynight*.yaml` and both `formats.md` examples.
- `pkg/gametime/daynight3d`: adapter tests for keyed, unkeyed, non-finite and nil inputs, and `Example_scene` against a built scene.
- `pkg/scenemodel`: `TestRendererFollowsRuntimeEnvironmentChanges` renders a scene, applies another scene's sky, fog and exposure to it, and matches a fresh render of the other scene byte for byte on the direct and HDR paths, for gradient and color skies; `TestEnvironmentSetGradientSky`.
- `pkg/render3d`: `TestWriteCubemapHDR`; `tools/gameschema`: the daynight schema accepts both fixtures and rejects negative `fogDensity` and `exposure` and unknown stop keys.
