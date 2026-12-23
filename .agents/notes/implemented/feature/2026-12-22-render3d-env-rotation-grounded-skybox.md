# Agent Note: Runtime environment controls, L2 SH rotation, and GroundedSkybox

Status: implemented

## Problem

`pkg/render3d` and `pkg/scenemodel` lacked interactive runtime controls for environment presentation:

1. `sceneSkyboxWGSL` hardcoded mip `0.0` and `r.skyCube` was uploaded with a single mip level unless `SkyDoc.Update` was set, so blurred HDRI backdrops were unavailable and backdrop radiance could not be scaled independently of PBR IBL lighting or scene exposure.
2. `SkyDoc.Rotation` baked rotation into CPU cubemap texels at load time (`CubemapFromHDREquirectangularRotated`, `ProceduralSkyHDRCubemap`, `PhysicalSkyHDRCubemap`), making 60 FPS interactive lighting turntables impractical without rebuilding and re-uploading cubemaps and prefilter chains.
3. `SkyboxWGSL` and `sceneSkyboxWGSL` always rendered an infinite sky sphere, leaving products and vehicles floating above HDRI panoramas instead of resting on a parallax-accurate virtual ground plane.

This builds directly on [3D skybox and image-based lighting (IBL)](./2026-11-24-render3d-skybox-and-ibl.md) and [procedural HDR sky](./2026-12-06-procedural-hdr-sky.md).

## Decision

We extend the existing uniform blocks and WGSL shaders across `pkg/render3d`, `pkg/sceneformat`, and `pkg/scenemodel` so every control runs at 60 FPS with zero GPU cubemap allocations or bind-group recreations:

- **Exact L2 spherical-harmonic rotation (`IrradianceSH.Rotate`)**: `pkg/render3d/env_controls.go` computes the exact float64 orthogonal Wigner-D matrices for L=0 (invariant), L=1 (3x3 permutation matching `(y, z, x)` order), and L=2 (5x5 real SH matrix constructed directly from five canonical unit directions matching `[xy, yz, 3z^2-1, xz, x^2-y^2]`). Because Lambertian cosine-lobe convolution weights (`A0`, `A1`, `A2`) are constant within each band, rotating pre-convolved coefficients commutes identically with convolution.
- **GPU lookup rotation on `SkyboxUniform`, `IBLUniform`, and `ProbeIBLUniform`**:
  - `SkyboxUniform` (`SkyboxUniformSize = 160` bytes) adds `BackgroundBlurriness`, `BackgroundIntensity`, `MaxLOD`, `Rotation`, `CameraPos`, and `Grounded` (`GroundedSkyboxParams`), encoding the inverse 3x3 rotation rows (`R^T`) and orthographic/reversed-Z flags directly in the uniform block.
  - `IBLUniform` (`IBLUniformSize = 208` bytes) adds `Rotation`. `IBLUniform.Encode` rotates `SH` on the CPU via `IrradianceSH.Rotate` and writes `R^T` for GPU specular prefilter lookups in `IBLWGSL` and `pbr_hooks.go` inline IBL.
  - `ProbeIBLUniform` (`ProbeIBLUniformSize = 304` bytes) adds `SkyRotation` to rotate only `probe_ibl_sky` lookups on the GPU while leaving local world-space reflection probes (`probe0`/`probe1`) and local light-probe SH untouched. `scenemodel.Renderer` caches the rotated environment SH once per `(baseSH, envRot)` pair and sets `SkyRotation = r.EnvironmentRotation()` across meshes, terrain foliage, and fur.
  - All WGSL rotation helpers guard `dot(r, r) < 1e-12` so zero-initialized fallback uniform buffers (such as `skin_texture.go` and `pbr_hooks.go`) stay NaN-free without requiring explicit identity initialization.
- **Background blurriness and independent intensity**: `scenemodel.Renderer.setupSkybox` always generates linear box-filtered mip chains when `sky.Size > 1`, so `BackgroundBlurriness` in `[0, 1]` samples `blurriness * skyCube.MaxLOD()` trilinearly on demand. `BackgroundIntensity` multiplies skybox radiance in linear space before exposure/tone mapping (and scales `ClearColor` for `SkyColor`) without altering `IBLIntensity` or PBR shading.
- **Ground-projected skybox (`GroundedSkyboxParams`)**: For `Radius > 0` and `Height > 0`, `skybox_project_grounded` (and CPU reference `ProjectGroundedSkyboxDirection`) shifts ray origin relative to the dome center `(Center.X, Center.Y + Height, Center.Z)` and computes `t = min(t_sphere, t_plane)` where `t_plane` intersects `y = Center.Y` only when `dir.y < -1e-6` and the camera is above the floor. Taking `min(t_sphere, t_plane)` guarantees exact identity at the capture origin, `C^0` continuity across the floor-dome seam and horizon, and zero division-by-zero or NaN when `dir.y` approaches 0 or the camera moves outside the dome. Orthographic cameras reconstruct per-pixel ray origins and parallel directions directly from `inv_view_proj` at clip depths `0.0` and `1.0` without extra uniform matrices.
- **Scene format & runtime API**: `sceneformat.EnvironmentDoc` adds `backgroundBlurriness` (`[0, 1]`) and `backgroundIntensity` (`*float32`, defaulting to `1` while preserving explicit `0`); `sceneformat.SkyDoc` adds optional `groundProjection` (`GroundProjectionDoc{Height, Radius, Center}`). `scenemodel.Renderer` exposes `SetBackgroundBlurriness`/`BackgroundBlurriness`, `SetBackgroundIntensity`/`BackgroundIntensity`, `SetEnvironmentRotation`/`EnvironmentRotation`, `SetSkyboxRotation`/`SkyboxRotation`, and `SetGroundedSkybox`/`GroundedSkybox`.

### Uniform & shader constraints

- WebGPU per-stage texture/sampler counts are unchanged (zero new textures or samplers added to any shader).
- `ProbeIBLWGSL` grows by ~250 bytes, keeping every `scenemodel` shader variant well below the 64 KiB WGSL source limit.
- `Encode` on `SkyboxUniform`, `IBLUniform`, and `ProbeIBLUniform` remains zero-allocation.

## Alternatives considered

### Re-baking CPU/GPU cubemaps on rotation changes

Re-running `CubemapFromHDREquirectangularRotated`, `ComputeIrradianceSHHDR`, and GPU PMREM prefiltering whenever rotation changes would keep uniform block sizes unchanged. We rejected this because even GPU PMREM prefiltering costs 30+ render passes per update and allocates or stalls during interactive dragging, whereas 3x3 direction rotation in WGSL plus 50-FLOP L2 Wigner-D SH rotation on CPU runs at 60 FPS with zero allocations and composes cleanly with `SkyDoc.Update` modes.

### Rotating `ProbeIBLUniform.SH` inside `ProbeIBLUniform.Encode`

Having `ProbeIBLUniform.Encode` automatically rotate `u.SH` by `u.SkyRotation` (mirroring `IBLUniform.Encode`) would simplify sky-only callers, but `ProbeIBLUniform.SH` frequently carries world-baked local `LightProbeGrid` irradiance that must not spin with sky rotation. Keeping `SkyRotation` scoped strictly to `probe_ibl_sky` while callers rotate sky-derived SH via `IrradianceSH.Rotate` avoids corrupting local light probes.

### Hardcoded 25-entry L2 Wigner-D table vs five-vector canonical projection

Transcribing a 25-entry symbolic polynomial table for the 5x5 real L2 SH rotation matrix is error-prone across different sign/Condon-Shortley conventions. Constructing the 5x5 orthogonal matrix directly from five canonical unit vectors transformed by `R` guarantees exact alignment with `ComputeIrradianceSHHDR`'s basis ordering and signs with ~50 float64 operations.

## Consequences

- **Benefit:** Interactive 60 FPS environment turntables, blurred HDRI backdrops, independent backdrop brightness balancing, and ground-projected product/vehicle showcases work across all NSGo GPU backends (including WebGL 2, GLES 3, WASM, and the headless software renderer) with zero runtime cubemap allocations.
- **Benefit:** `GroundedSkyboxParams` works seamlessly with perspective, orthographic, and `ReversedZ` projections and composes cleanly with `EnvironmentRotation`, `BackgroundBlurriness`, and `BackgroundIntensity`.
- **Cost:** Uniform buffer sizes grow slightly (`SkyboxUniformSize`: 80 -> 160 bytes, `IBLUniformSize`: 160 -> 208 bytes, `ProbeIBLUniformSize`: 256 -> 304 bytes), and `scenemodel.Renderer` allocates full mip chains for `r.skyCube` (+33% VRAM on the single sky cubemap).

## Testing

- `pkg/render3d/env_controls_test.go`: verifies `IrradianceSH.Rotate` against `ComputeIrradianceSHHDR` of rotated cubemaps across 90/180/arbitrary 3D quaternions, composition, inverse, non-unit/NaN sanitization; monotonic blur variance reduction; `BackgroundIntensity` backdrop scaling with pixel-identical PBR IBL lighting; coherent skybox + specular + diffuse SH rotation with zero `ResourceTotals` growth; and `GroundedSkyboxParams` parallax, dome projection, horizon continuity, `ReversedZ`, orthographic cameras, and composition.
- `pkg/sceneformat/env_controls_test.go` and `pkg/sceneformat/merge_test.go`: verify YAML round-trip (including explicit zero `backgroundIntensity` and omitted/flow `center`), range/finiteness validation, strict unknown-field rejection, 3-way merge, and schema sync (`go run ./tools/gameschema -check`).
- `pkg/scenemodel/env_controls_test.go`: verifies end-to-end GPU rendering of `BackgroundBlurriness`, `BackgroundIntensity`, coherent `SetEnvironmentRotation` (and independent `SetSkyboxRotation`) with zero cubemap allocations, `GroundedSkybox` parallax, and compatibility with `SkyDoc.Update: "automatic"`.
