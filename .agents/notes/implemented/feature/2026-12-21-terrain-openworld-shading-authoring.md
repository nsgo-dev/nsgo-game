# Agent Note: Open-world terrain shading and authoring in render3d and world3d

Status: implemented

## Problem

Open-world terrains built on `render3d.TerrainMaterial` and `world3d.Heightmap` (see [splat-map multi-layer terrain materials](./2026-11-25-world3d-terrain-splat-materials.md)) previously suffered from three gaps:

1. **Visible distant tiling repetition**: every layer sampled a single repeating planar or triplanar UV scale, producing obvious periodic grids across large hillsides.
2. **Manual splat authoring boilerplate**: `pkg/world3d` offered no rule-based generator mapping elevation, slope, compass aspect, curvature, and seeded noise to a normalized 8-layer `*TerrainSplatMap`.
3. **No spline corridor stamping**: carving roads, rivers, or footpaths required hand-written loops to conform `Heightmap.Heights`, renormalize `TerrainSplatMap` weights, clear `FoliageDensity`, and compute dirty world rectangles for chunk invalidation.

## Decision

Extend the existing CPU/GPU terrain split without breaking backward compatibility for existing `TerrainMaterial` callers or `*.terrain.yaml` documents:

- **Stochastic anti-tiling and distance macro/micro blending (`pkg/render3d/terrain_material.go`, `pkg/render3d/terrain_loader.go`, `pkg/world3d/terrain_format.go`)**:
  - `TerrainMaterialUniformSize` grows from 544 to 704 bytes (`macro_params`, `macro_var_params`, and per-layer `macro_uv_params`, packing `stochastic_scale` into the previously unused `uv_params.w` lane).
  - `TerrainMaterialBindGroupLayout` adds `TerrainMacroAlbedoBinding` (binding 8, sRGB 2D, 1×1 white fallback) and `TerrainMacroNormalBinding` (binding 9, linear 2D, 1×1 flat-normal fallback), reusing `terrain_layer_samp`. Fragment texture bindings increase from 5 to 7 (still well under the WebGL 2 / GLES 3 16-unit limit), and `scenemodel`'s terrain shaders pick up both bindings automatically via `TerrainMaterialBindGroupLayout`, `TerrainMaterialBindingsWGSL`, and `TerrainFragmentBlendWGSL`.
  - Per-layer stochastic anti-tiling (`StochasticAntiTiling`, `StochasticScale`) skews UV space into a hex/triangle lattice (`terrain_hex_grid`), squares and normalizes barycentric weights for C1 edge continuity, hashes each integer lattice vertex with an exact 32-bit unsigned integer bit-mix (`terrain_hash_u32` / `terrain_stochastic_hash`, converting 24-bit quotients to exact IEEE754 floats for bit-identical GPU/CPU agreement immune to FMA or trig differences), rotates and offsets each of the 3 taps, supplies analytically rotated `ddx`/`ddy` gradients to `textureSampleGrad` so mip selection stays artifact-free in non-uniform branches, and un-rotates tangent-space normal XY into base `(+U, -V, +N)` tangent space via `R(+angle)` (conjugating `R(-angle)` by the glTF/OpenGL `-V` bitangent flip `diag(1, -1)`).
  - Distance macro blending (`TerrainMacro`, `EvaluateTerrainMacroFactor`) computes camera distance uniformly for both perspective (`camera.eye.w > 0.5`) and orthographic (`-view_pos.z`) views, smoothly cross-fades planar layer samples toward `MacroUVScale` over `[StartDistance, EndDistance]`, and optionally applies multiplicative linear albedo variation and tangent-space normal perturbation from `VariationAlbedoImage` and `VariationNormalImage`.
  - `EvaluateTerrainMaterial` adds opt-in `SampleMaterialTextures` mode (plus `UV`, `CameraDistance`, and pre-sampled macro overrides) matching WGSL math directly. `lightbake.RenderCamera` keeps pre-sampling from its decoded texture cache: it blends stochastic taps through the exported `TerrainStochasticTaps` and `TerrainStochasticTap.UnrotateNormal` (the hex grid, hash and normal un-rotation the reference uses), measures `CameraDistance` from the camera as `terrain_camera_distance` does rather than from the ray origin, and passes `MacroSamples` and the macro variation samples, so its reference renders match the shader.
  - `TerrainDoc` gains optional `macro` and per-layer `stochastic`, `stochasticScale`, and `macroUVScale` fields with strict validation, backward-compatible defaults, asset reference tracking in `pkg/tooling/assetcheck` and `pkg/tooling/refs`, and deep cloning in `pkg/editor/terrain.go`.
- **Procedural auto-splat (`pkg/world3d/terrain_autosplat.go`)**:
  - `GenerateAutoSplatMap(hm, rules)` validates finite heightmap fields and samples, evaluates world elevation, slope angle, compass aspect (smoothly faded to zero on dead-flat terrain where azimuth is undefined), discrete Laplacian curvature using actual clamped stencil arm lengths (zero boundary artifact on flat tilted planes; positive convex ridges, negative concave basins), and 3-octave SplitMix64 value fBm noise at texel centers matching `TerrainSplatMap.SampleUV`.
  - Per-texel weights are quantized into `uint8` channels summing strictly to `255` via deterministic largest-remainder apportionment so every texel sums to `1.0` without rounding drift.
- **Spline road/river/trail stamping (`pkg/world3d/terrain_spline.go`)**:
  - `StampSpline(hm, splat, curve, opts)` validates finite heightmap inputs and matching `splat0`/`splat1` dimensions for 5..8 layers, discretizes `curve` along arc length (handling zero-length and closed curves safely), projects only the local bounding window around each polyline segment onto heightmap vertices, texel-center splat coordinates, and vertex-aligned `DensityMap` coordinates, applies C1 smoothstep shoulder falloff across `SplineHeightConform` / `SplineHeightCutOnly` / `SplineHeightFillOnly` / `SplineHeightNone`, renormalizes painted splat weights with largest-remainder quantization, and returns the tight dirty `TerrainWorldRect` (`Valid == false` when completely out of bounds).

## Alternatives considered

- **Floating-point hashes (`fract(sin(...))` or `fract(dot(...))`)**: Shorter to write, but large-argument `sin` varies across GPU trig implementations, and `fract(dot(...))` amplifies 1-ULP FMA-vs-unfused rounding differences across arm64 Go CPU and GPU interpreters into visible UV/angle drift. Hashing integer lattice coordinates with exact `u32` bit-mixing (`terrain_hash_u32`) and scaling 24-bit integers by `2^-24` is bit-identical across every CPU and GPU backend.
- **`textureSample` with `dpdx`/`dpdy` on rotated UVs instead of `textureSampleGrad`**: Would produce false mip-level spikes (dark seams) along hex triangle boundaries where per-vertex hashes jump discontinuously and would violate WGSL uniform control-flow rules inside per-layer branches. Passing analytically rotated derivatives to `textureSampleGrad` keeps mipmaps artifact-free and branch-safe on every backend.
- **Naive per-channel `math.Round(w * 255)` quantization for auto-splat and spline painting**: Rounds 4 equal 0.25 weights to 64×4 = 256 (or 8 equal 0.125 weights to 32×8 = 256), breaking strict `sum == 1.0` invariants on raw texels. Deterministic largest-remainder apportionment guarantees `sum == 255` at every texel.

## Consequences

- **Benefits**:
  - Eliminates visible periodic grid repetition on open-world terrains with zero shader permutations and zero regressions when disabled (`TestTerrainMaterialFourLayerShadowedGolden` passes unchanged).
  - Enables declarative elevation/slope/aspect/curvature/noise biome texturing and single-call spline road/river/trail authoring integrated directly with `Terrain.InvalidateWorldRect`.
- **Costs**:
  - Enabling `StochasticAntiTiling` triples texture taps per active stochastic layer (3 taps per map instead of 1); enabling `Macro` doubles planar taps beyond `StartDistance`. Both features are opt-in and zero-cost when disabled.
  - `TerrainMaterialUniformSize` increases from 544 to 704 bytes (+160 bytes per terrain material uniform buffer).
- **Verification**:
  - `pkg/render3d/terrain_material_test.go` and `terrain_loader_test.go` verify WGSL compilation and declaration order, uniform layout and validation, stochastic anti-tiling periodicity removal and GPU-vs-CPU parity (including normal un-rotation), distance macro blending and variation texture parity, and YAML loading.
  - `pkg/render3d/lightbake/camera_terrain_internal_test.go` compares `RenderCamera`'s terrain shading with `SampleMaterialTextures` evaluation for a stochastic layer with macro blending and variation textures, near and beyond the blend range.
  - `pkg/world3d/terrain_autosplat_test.go`, `terrain_spline_test.go`, and `terrain_editor_format_test.go` verify determinism, strict `sum == 1.0` normalization, all terrain constraints and height modes, foliage clearing, dirty world rect bounds, YAML round-trip/rejection, and invalid-input error wrapping.
