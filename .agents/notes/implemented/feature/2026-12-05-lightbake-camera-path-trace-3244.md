# Agent Note: Path-traced camera renders in lightbake

Status: implemented

## Problem

`pkg/render3d/lightbake` holds a deterministic pure-Go path tracer (SAH BVH, Lambertian materials, light and emissive next-event estimation, sky, multi-bounce paths, seeded SplitMix64 RNG), but its only entry points integrate lightmap texels and probes. A scene file could be rendered only through the rasterizer, so there was no Cycles-style reference still with soft global illumination and no ground truth to compare the rasterizer's diffuse lighting against (#3244). `BakeScene` cannot simply be pointed at a camera: it keeps only `lightmap.static` drawables and `bake: static` lights and fails without them.

An earlier revision of the pull request for #3244 added a separate `CameraOptions` type (position, target, up, FOV, ortho height) with its own validation. It duplicated `scene3d.Camera`, had no caller, and its `Normalize` could return `Far <= Near` with a nil error; it is gone.

## Decision

`RenderCamera(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error)` path-traces the camera's view and returns linear radiance per pixel; `RenderCameraImage` tone-maps it with `built.Environment.ToneMap` through `render3d.ApplyToneMap` (`CameraImage.ToneMap`). The camera is the existing `*scene3d.Camera`, so `scenemodel.Camera.SceneCamera` and `Built.ActiveCamera` cameras work in both projections; primary rays unproject jittered pixel positions through the inverse view-projection matrix, which is how `scene3d.Camera.ScreenRay` builds rays.

- **Collector**: `cameraScene` takes every visible, enabled drawable and every visible, enabled light whose `bake` is not `off`. It shares `partMaterial`, `staticLightFromScene` and `buildBakeSky` with `BakeScene`, and `forEachWorldTriangle` with `Bake`, so a material, light or triangle converts the same way in both. The extraction leaves `BakeScene` output byte-identical (checked by hashing every file of the baked-room bake before and after).
- **Radiance convention**: the existing estimators already return irradiance / π (`evalDirectLights` divides by π, `sampleDirectEmissive` weights by 1/π, and a cosine-sampled `traceIndirectPath` averages to irradiance / π because it multiplies throughput by albedo and adds albedo times irradiance / π at each hit). So a pixel's outgoing radiance is `Emissive + albedo * (direct + emissive NEE + clamped indirect path)` with no extra factor, which equals the Lambertian term of `render3d.EvaluatePBR`. The issue text assumed the indirect path returns π × radiance; reading the estimators showed it does not.
- **Background**: `Sky.background` is the sky without `Ambient`; `Sky.eval` is `Ambient + background`, unchanged for bakes. A primary miss returns `background`, since ambient models irradiance, not a visible background.
- **Determinism**: each sample builds its RNG with `newTexelRNG(Seed, x, y, sample)` and workers pull fixed 16×16 tiles that write disjoint pixels, so the output does not depend on `Workers`.
- **Options**: `Width` and `Height` are required (at most `MaxCameraImageSize`); `Samples` defaults to 64 and `Bounces` to 3, with negative or over-limit values (`MaxCameraSamples`, `MaxCameraBounces`) refused; `DirectOnly` traces no bounces; `Seed` 0 means 1.
- **CLI**: `game render -renderer raster|pathtrace` (default `raster`) with `-spp`, `-bounces` (`0` means `DirectOnly`) and `-seed`. Setting `-msaa` or `-shading` with `pathtrace`, or a path tracer flag with `raster`, exits with a usage error.

## Alternatives considered

- **A dedicated camera description (`CameraOptions`) in lightbake**: lets the package validate look-at parameters itself, but duplicates `scene3d.Camera` and its projection defaults, and every caller already has a `scene3d.Camera` from the scene; dropped.
- **Copy `BakeScene`'s collection and `Bake`'s triangle loop into the camera path**: no edits to the bake path, but two copies of material, light and triangle conversion would drift; the helpers are small and the bake output stays byte-identical.
- **Call `scene3d.Camera.ScreenRay` per sample**: shortest code, but it inverts the view-projection matrix on every call; the render inverts it once.

## Consequences

- **Benefits**: a scene file renders with soft global illumination, color bleeding, emissive lighting and sky occlusion without baking, and the rasterizer gains a diffuse ground truth.
- **Costs**: the BRDF stays Lambertian (`metallic` only darkens albedo), and transmission, alpha, the environment LUT and fog, depth of field, motion blur, denoising and skinned or morphed poses are not modeled. Shadow modes (`castShadow`) are ignored: every drawable is visible and occludes. Indirect paths are clamped like bakes (`maxIndirectClamp`), which trades a little energy for fewer fireflies.
- **Testing**: `camera_internal_test.go` checks an emissive quad renders its exact radiance, a miss returns the solid sky without ambient, a plane under a directional light matches `albedo * intensity * cos(theta) / pi` within 1e-5, renders are identical across runs and for `Workers` 1 and 8 while a new seed changes them, `CameraImage.ToneMap` equals `render3d.ApplyToneMap`, and option validation. `camera_test.go` holds goldens for the issue's repro scene (no `lightmap` blocks) and the baked-room scene, and checks that a `bake: off` light is skipped. `internal/gamecli/render_test.go` covers the flags and the same-seed byte-identical PNG. Not covered yet: a comparison against `render3d.EvaluatePBR` itself, whose GGX specular and Fresnel weighting the path tracer does not model.
