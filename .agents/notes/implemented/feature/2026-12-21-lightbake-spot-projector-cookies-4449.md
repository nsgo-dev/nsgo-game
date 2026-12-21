# Agent Note: Spot light projector cookies in lightbake

Status: implemented

## Problem

The real-time rasterizer shades spot light projector cookies via `render3d.EvaluateSpotCookie` and `SpotCookieViewProj` (with roll orientation from `SpotLight.Up`, see [spot-light-projector-cookies](2026-12-06-spot-light-projector-cookies.md) and [spot-cookie-roll](../bug-fix/2026-12-21-spot-cookie-roll-4450.md)), and `scenemodel.Build` loads `light.projector` onto `scenemodel.Light.Projector`. However, `pkg/render3d/lightbake` ignored both `Projector` and light node roll: `StaticLight` carried neither field, so `RenderCamera`, `Bake` / `BakeScene` lightmaps, `BakeLightProbeGrid`, and caustic photon emission all rendered projected spot lights as plain cones (#4449).

## Decision

- **Extend `lightbake.StaticLight` with GPU-free projector fields** (`tracer.go`, `scene.go`, `cookie.go`):
  - Add `Up math3d.Vec3` (matching `render3d.SpotLight.Up`) and `Projector image.Image` (matching every texture field on `lightbake.Material`, since `lightbake` runs offline on CPU without a `*gpu.Device`).
  - `staticLightFromScene` sets `Up` from the light node's rotated local `+Y` axis (`rot.RotateVec3(math3d.Vec3Up())`, falling back to `Vec3Up()` on degenerate rotation, identical to `scenemodel.lightNodeUp`) and extracts `l.Projector.Image` or decodes a KTX2 projector's base level through the shared `ktx2Cache` (`decodeProjectorImage`).
- **Precompute per-light `spotCookie` evaluators matching `render3d.EvaluateSpotCookie`** (`cookie.go`):
  - `buildSpotCookies(scene.Lights)` returns `nil` whenever no `LightSpot` carries a non-nil `Projector` (guarding typed-nil `image.Image` values), so unprojected scenes perform zero allocations and zero extra arithmetic and stay bit-for-bit identical across `RenderCamera`, `Bake` / `BakeScene`, and `BakeLightProbeGrid`.
  - For each projected spot light, `spotCookie` caches the matrix returned by `render3d.SpotCookieViewProj` and the straight-alpha RGBA8 pixels returned by `render3d.PixelBufferFromImageRGBA8` (deduplicated across lights sharing a comparable `image.Image`, guarded with `reflect.ValueOf(l.Projector).Comparable()` so interface-wrapped non-comparable values never panic).
  - `spotCookie.eval(worldPos)` mirrors `render3d`'s `sampleCookieProjected` + `sampleLinearRGB` line-for-line in `float64` (NaN-safe `clip.W > 1e-6`, `[0, 1]^2` UV check, bilinear clamp-to-edge filtering over an IEC 61966-2-1 `[256]float64` sRGB-to-linear LUT, returning `(0, 0, 0)` behind the light or outside the projected square and `(1, 1, 1)` inside `[0, 1]^2` if the image has empty bounds).
- **Include `LightDoc.Projector` in `sceneformat.LightmapSceneHash`** (`pkg/sceneformat/lightmap_hash.go`):
  - Hash `"projector"` + `l.Projector` only when non-empty, matching `Temperature`, `Shape`, and `Angle` so unprojected scenes keep their existing sidecar hashes while adding or changing `light.projector` invalidates stale lightmaps in `game check`.
- **Apply `evalSpotCookie` across all four lighting paths** (`tracer.go`, `probes.go`, `camera.go`, `caustics.go`):
  - `evalDirectLights` (lightmap direct + indirect bounces, probe indirect bounces), `bakeSingleProbe` (probe direct SH), `directLight` (`RenderCamera` direct, bounces, random-walk SSS exits, effect compositing), and `traceCausticPhoton` (spot caustic photon flux at first target hit) all evaluate `rt.evalSpotCookie` and skip occluded/zero-cookie work early when the cookie factor is black.
  - Because `directLight` precomputes each light's RGB `weight` on the host before packing `directBatch` (`camera_lighting.go`), `Hardware`, `HardwareShadows`, and `HardwareShading` all inherit exact spot cookie modulation natively without disabling GPU shading batching.

## Alternatives considered

- **Store `*render3d.GPUTexture` on `lightbake.StaticLight` and call `render3d.EvaluateSpotCookie` directly**: `render3d.UploadTexture` requires a live `*gpu.Device`, whereas `scenemodel.Built`, `BakeScene`, `Bake`, `BakeLightProbeGrid`, and CPU `RenderCamera` are GPU-free offline APIs whose `Material` textures are all `image.Image`. Keeping `StaticLight.Projector` as `image.Image` and reusing `render3d.SpotCookieViewProj` + `render3d.PixelBufferFromImageRGBA8` preserves GPU-free offline baking while matching `render3d.EvaluateSpotCookie` bit-for-bit.
- **Disable `HardwareShading` when any spot light has a projector**: unnecessary because `lightingWGSL` never computes light color or attenuation on the GPU; it multiplies the BRDF by the host-computed `weight` already packed per light in `directBatch`. Multiplying `cookie` into `weight` (and skipping black cookies) preserves full GPU lighting batching (`HardwareLightSamples > 0`) with identical results.
- **Sample the cookie at `l.Position + dir` instead of `hit.Pos` during caustic photon emission**: while perspective projection is ray-scale invariant mathematically, evaluating at `hit.Pos` avoids float32 cancellation for lights far from the origin and matches `EvaluateSpotCookie(spot, hit.Pos)` at the exact target intersection point.

## Consequences

- **Benefits**: `RenderCamera` (CPU and `Hardware`/`HardwareShadows`/`HardwareShading`), `Bake`/`BakeScene` lightmaps (direct and multi-bounce GI), `BakeLightProbeGrid`, and spot-light caustics all project RGB/monochrome cookies matching `render3d.EvaluateSpotCookie` bit-for-bit, including node roll (`Up`) and straight-down orientations (`rotX = -pi/2`) as well as KTX2 projector textures. Scenes without projectors remain byte-identical with zero overhead.
- **Costs**: `StaticLight` grows by one `math3d.Vec3` and one `image.Image` interface header (28 bytes), and `spotCookie.sampleLinearRGB` mirrors `render3d`'s `GPUTexture.sampleLinearRGB` formula in `lightbake` (guarded by exact-equality tests against `render3d.EvaluateSpotCookie` across multiple textures and orientations).
- **Testing**: `cookie_internal_test.go` and `cookie_test.go` verify exact bit-for-bit parity with `render3d.EvaluateSpotCookie` across 4 textures × 6 orientations (including rolled `Up` and straight-down), `RenderCamera` CPU + GPU (`Hardware`, `HardwareShadows`, `HardwareShading`), `Bake` direct + bounce GI, `BakeLightProbeGrid` direct + roll, end-to-end `scenemodel.Build` -> `RenderCamera`/`BakeScene` (PNG and KTX2), caustic gating and stained-glass tinting, zero-projector bit-for-bit identity, and non-finite / empty / typed-nil / non-comparable edge cases under `-race`.
