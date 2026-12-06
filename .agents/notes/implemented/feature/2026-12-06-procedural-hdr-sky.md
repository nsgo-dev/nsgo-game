# Agent Note: Procedural HDR sky baking with horizon curve and sun disk

Status: implemented

## Problem

`sceneformat.SkyDoc` defined `kind: procedural` with `top`, `horizonCurve`, `rotation`, `radianceSize` and `sunDiskScale` in [sky settings](../../implemented/architecture/2026-11-29-sky-settings-1390.md), but `validateSky` rejected `horizon` and `ground` on `procedural` skies and `scenemodel` left `Environment.SkyCubemap` nil for `SkyProcedural`. Scenes authoring a procedural sky parsed without error and rendered with no skybox and no sky IBL.

## Decision

Bake `environment.sky` kind `procedural` once on the CPU at `scenemodel.BuildWith` time into the existing `render3d.HDRCubemap` skybox and IBL path:

- **`render3d.ProceduralSky` and `ProceduralSkyHDRCubemap`** (`pkg/render3d/ibl_hdr.go`): for each cubemap texel direction `d`, apply the inverse of `Rotation` (fixed-axis order `Rz * Ry * Rx`, matching `sceneformat.ObjectLocalTransform3D`), then mix `Horizon` toward `Top` (upper hemisphere `d.Y >= 0`) or `Ground` (lower hemisphere `d.Y < 0`) by `clamp(1 - pow(1 - |d.Y|, 1/Curve), 0, 1)` where zero `Curve` defaults to `DefaultProceduralSkyCurve` (`0.15`, matching Godot's `ProceduralSkyMaterial` curve where smaller values sharpen the horizon band). When `SunAngularRadius > 0` and `SunColor` is non-zero, add a smooth-edged HDR sun disk (full core up to `0.75 * r`, smoothstep rim to `r`) toward `-SunDir` across the upper hemisphere (`d.Y >= 0`, so the ground occludes the disk below the horizon), preserving linear values above `1.0`.
- **`sceneformat.SkyDoc`** (`pkg/sceneformat/scene3d.go`): accept `horizon` and `ground` on `SkyProcedural` as well as `SkyGradient` (still refusing `zenith` on non-`gradient` and refusing `horizon`/`ground` on `color`, `hdr` and `physical`), add `EffectiveTop` (`"#3d6194"`) and `EffectiveHorizonCurve` (`0.15`), and update the field doc comments and published JSON schemas.
- **`scenemodel.BuildWith` and `lightbake.BakeScene`** (`pkg/scenemodel/build.go`, `pkg/scenemodel/environment.go`, `pkg/render3d/lightbake/scene.go`): bake the procedural sky in `bakeProceduralSky` after the object walk so `Built.Lights` is already populated, reading the first visible, enabled directional light's world `-Z` (including `parent`'s world transform) and `lightLinearColor * intensity` (including `temperature`) with base angular radius `1.5° * sunDiskScale` (clamped to `pi`). Face size is `radianceSize` when non-zero and `128` otherwise. IBL follows the gradient policy (`EffectiveIBLIntensity` stays `0` unless `iblIntensity` is set, then `computeEnvIBL` runs on the baked cubemap, capped at 128 pixels per face when `radianceSize > 128`). `lightbake` samples `Environment.SkyCubemap` for `SkyProcedural` just like `SkyHDR` and `SkyPhysical`.

## Alternatives considered

- **GPU sky shader rendered live per frame**: avoids cubemap resolution limits and tracks animated directional lights automatically, but requires a second skybox shader path, separate reflection/IBL cubemap baking, and divergence from the existing `HDRCubemap` upload and `PostTarget` linear output pipeline. Deferred to future live `update` mode work.
- **Re-baking a smaller 32-pixel cubemap for procedural IBL (like `SkyHDR` and `SkyPhysical`)**: saves a few milliseconds at high `radianceSize`, but a 1.5° sun disk can fall between texel centers at 32 pixels per face and lose its directional energy in spherical harmonics and prefiltered specular. Running `computeEnvIBL` on the baked cubemap (capped at 128 pixels per face when `radianceSize > 128`) keeps the sun's energy accurate without huge allocations at `radianceSize: 2048`.
- **Accepting `horizon` and `ground` on `SkyPhysical` too**: `physical` scattering derives its horizon and ground from atmospheric parameters rather than authored tint colors.

## Consequences

- **Benefits**: outdoor scenes authored in YAML get a tone-mapped HDR procedural sky with horizon shaping, sky rotation, an aligned sun disk, lightmap baker sampling, and opt-in IBL across every GPU backend (including headless software rendering and `PostTarget`) with zero new shaders.
- **Costs and limits**: moving a directional light after `Build` (for example from a timeline) does not re-bake the sun disk; `sky.update` modes remain recorded-only in `sceneformat`.
