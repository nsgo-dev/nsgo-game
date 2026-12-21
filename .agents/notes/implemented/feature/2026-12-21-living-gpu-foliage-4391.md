# Agent Note: Living GPU terrain foliage — wind gusts, interactive actor bending, Bayer distance fade, and shadow casting

Status: implemented

## Problem

Instanced 3D terrain foliage in `pkg/world3d` and `pkg/scenemodel` was previously static, popped abruptly at `MaxDistance`, and cast no shadows (#4391):

1. `world3d.FoliageField.CollectVisible` computed smooth per-instance `FoliageInstance.Fade` (`1.0 -> 0.0`), but `scenemodel/renderer_terrain.go` uploaded only transforms via `fp.instBuf.Upload(r.foliageMatScratch, nil, nil)`, silently dropping `Fade`.
2. Neither `FoliageLayerDoc` / `FoliageLayer` nor `scenemodel.Renderer` supported wind direction, sway speed/strength, travelling gust waves, deterministic per-instance phase, or interactive actor bending/trampling.
3. `scenemodel.Renderer.RecordShadows` rendered terrain chunks and fur into directional, CSM, spot, and point shadow passes, but never submitted instanced foliage casters.

## Decision

Extend `pkg/world3d` and `pkg/scenemodel` with a shared GPU foliage deformation, fade, and shadow-casting pipeline while keeping existing `*.foliage.yaml` / `*.terrain.yaml` files and static scenes backwards-compatible:

- **Foliage YAML and runtime configuration (`pkg/world3d/foliage_format.go`, `foliage.go`)**:
  - Add optional `Wind` (`FoliageWindDoc` / `FoliageWind`), `InteractiveBend` (`FoliageBendDoc` / `FoliageBend`), and `CastShadows *bool` (defaults to `true`) to `FoliageLayerDoc` and `FoliageLayer`. Every new numeric field is strictly validated (`NaN`, `±Inf`, negative values, zero-length wind direction, stiffness outside `[0, 1]`) with `*loaderr.Error` field paths under both standalone `*.foliage.yaml` and terrain-embedded `foliage:` layers.
  - Add `FoliageInstance.Phase` derived deterministically from world XZ coordinates via `foliageInstancePhase(x, z)` so `Scatter`'s existing PRNG stream and `ExplicitInstances`'s independence from `Seed` remain untouched and steady-state `CollectVisible` keeps zero allocations. Add `FoliageField.CollectOutsideFrustum` to append off-frustum in-range scattered instances cleanly for shadow casting without duplicating visible instances.
- **Per-instance custom packing and shared GPU deformation (`pkg/scenemodel/terrain.go`, `renderer_terrain.go`, `ssao.go`)**:
  - Add runtime `FoliageWind` and `FoliageInteractor` (up to `MaxFoliageInteractors = 8` world-space spheres or capsules via `Capsule: true` + `EndPosition`) with `Renderer.SetFoliageWind`, `FoliageWind`, `SetFoliageInteractors`, and `FoliageInteractors`, sanitizing non-finite and negative values at the boundary and normalizing wind directions in `float64` via `math.Hypot` so large vectors never overflow.
  - Pack clamped `inst.Fade` (`custom.x`), finite `inst.Phase` (`custom.y`), and world-space instance root XZ (`custom.zw`, before part `LocalMatrix`) into `render3d.InstanceBuffer` custom attributes (`@location(8)`).
  - Extend foliage draw bind groups with a dedicated `foliageDrawLayout` carrying `FoliageAnimUniform` (336 bytes, including `local_y_row` from row 1 of `FoliagePart.LocalMatrix` and `inv_max_height` derived from the full layer's transformed bounds across all parts) at `@group(2) @binding(6)` with vertex-only visibility (`gpu.StageVertex`), leaving the non-foliage `drawLayout`, `sceneLayout`, 4-bind-group ceiling, and 12-UBO fragment budget untouched.
  - Share one `foliage_deform_world(...)` WGSL function across the main foliage pass (all `Shading` modes), SSAO depth prepass (`ssao.go`), and all shadow passes: vertices compute instance-local height `inst_y = dot(vec4(local_pos, 1), local_y_row)`, bend by `pow(clamp(inst_y / layerMaxH, 0, 1), heightExp)` (guarded against `pow(0.0, ...)`, keeping `inst_y <= 0` rooted) with directional sway + travelling gust peaks anchored to `custom.zw` + smooth radial sphere/capsule push (using `(cos(phase), sin(phase))` fallback when an actor sits directly over a stem to prevent division by zero).
  - Inject 4x4 Bayer screen-door dithering (`in.inst_fade < 1.0 && in.inst_fade <= visibility_dither_threshold(in.clip.xy)`) into all foliage fragment stages (`ShadingLit`, `ShadingUnlit`, auxiliary AOVs, SSAO depth prepass, and shadow cutout pass) so `Fade >= 1` never discards and `Fade <= 0` discards completely.
- **Instanced foliage shadow casting across all four shadow passes (`pkg/scenemodel/renderer.go`, `renderer_terrain.go`, `dynamic.go`)**:
  - Allocate a lazily initialized 16-slot dynamic-offset light-space view-projection uniform buffer (`foliageShadowVPBuf`) and solid/cutout instanced shadow pipelines (`foliageShadowPipes`, `foliageShadowMaskPipes`) targeting `gpu.FormatDepth32Float`, validating handle `.Valid()` for device-loss recovery.
  - When shadows are active, `prepareTerrains` appends off-frustum scattered shadow casters (`CollectOutsideFrustum`) after `[0:visCount)` in the same `InstanceBuffer` so main/SSAO passes draw `[0:visCount)` and shadow passes draw `[0:shadowCount)` without popping when the camera turns away from scattered trees.
  - Submit instanced foliage casters (honoring `CastsShadows()`, layer mask, `AlphaBlend` and custom-material exclusion across main/SSAO/shadow passes via `foliageMaterial`, alpha-mask cutouts, alpha-hash, Bayer fade, and matching wind/bend vertex deformation) in directional, CSM, spot, and point shadow passes inside `RecordShadows`, and expand `worldBounds()` with sanitized foliage bounds padded horizontally by wind/gust sway amplitude.

## Alternatives considered

- **Placing `FoliageAnimUniform` in `@group(1)` (`sceneLayout`)** — Would share one binding across all foliage layers, forcing either a single global wind/bend profile for every layer (losing per-layer `heightExponent`, `maxHeight`, `stiffness`, and wind overrides) or extra dynamic offsets on the already crowded scene bind group. Adding binding 6 to a foliage-only `foliageDrawLayout` keeps per-layer parameters clean with zero fragment-UBO cost and zero overhead for scenes without foliage.
- **Consuming an extra `rng.float32()` inside `Scatter` for per-instance phase** — Simpler than hashing coordinates, but shifts every subsequent PRNG draw and breaks deterministic placement compatibility for existing seeds and `ExplicitInstances` (which must not depend on `Seed`). Hashing `(x, z)` yields uniform uncorrelated phases without moving a single existing instance.
- **Inferring capsule mode from `EndPosition != Vec3Zero()`** — Avoids a `Capsule bool` field, but turns any sphere placed away from the origin into a stretched capsule to `(0, 0, 0)` when a caller omits `EndPosition`. An explicit `Capsule bool` makes sphere literals safe by default while supporting arbitrary capsule endpoints including the origin.
- **Reusing a single non-dynamic uniform buffer for shadow `LightViewProj` across passes** — Because `dev.WriteBuffer` executes before command-buffer passes submit, overwriting one offset across directional, 4 CSM cascades, 4 spot tiles, and 6 point faces would cause every pass to read only the last written matrix. A 16-slot dynamic-offset buffer guarantees each shadow pass reads its own matrix in one submission.

## Consequences

- **Benefits**:
  - Instanced foliage dissolves smoothly via Bayer 4x4 dithering across `[FadeStart, MaxDistance]`, sways organically with travelling gusts, parts smoothly around moving sphere/capsule actors, and casts matching animated alpha-cutout shadows across directional, CSM, spot, and point lights on both full GPU and `NoGPUCompute` / software profiles.
  - Zero-value defaults preserve byte-identical YAML round-trips and static rendering for existing scenes; shadow and depth-prepass foliage pipelines compile lazily only when needed and release cleanly in `Renderer.Close()`.
- **Costs and known limits**:
  - Each foliage part owns a 336-byte `FoliageAnimUniform` buffer updated during `Prepare`/`PrepareScene`, and at most `MaxFoliageInteractors` (8) runtime interactors are evaluated per vertex.
  - Vertex normals are not analytically re-bent after wind/bend displacement; thin grass blades and foliage cards keep their instance-transformed normals for predictable shading and minimal vertex-shader cost.
