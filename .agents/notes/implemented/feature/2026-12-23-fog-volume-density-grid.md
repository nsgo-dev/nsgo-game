# Agent Note: 3D density, temperature, and flame grids on sceneformat fog volumes

Status: implemented

## Problem

`render3d.FogVolume` and `render3d.FogVolumePass` already support 3D density-texture ray marching (`FogVolumeDensityGrid`, `FogVolumeFire`) and OpenVDB decoding (`LoadOpenVDBBytes`, `DensifyFloat32`), and `smokeDomain` uses them for simulated plumes ([2026-12-06-smoke-fire-domains.md](2026-12-06-smoke-fire-domains.md)). However, `sceneformat.FogVolumeDoc` only described analytic boxes, ellipsoids, and cylinders with a single scalar density, leaving externally authored or baked volumes (Blender volume objects, VDB caches, raw voxel grids) with no representation in scene files (#4869).

## Decision

We extend version 4 `sceneformat.FogVolumeDoc` with optional `densityGrid`, `temperatureGrid`, `flameGrid` (`FogVolumeGridDoc`), and `fire` (`FogVolumeFireDoc`) blocks, decode them into `render3d.FogVolumeDensityGrid` and `render3d.FogVolumeFire` in `scenemodel.Build` via `BytesResolver`, upload each static density grid once to a `gpu.Dim3D` `FormatRGBA16Float` texture in `scenemodel.Renderer`, and track and validate all referenced grid files in `pkg/tooling/refs` and `pkg/tooling/assetcheck`.

### Schema and validation (`pkg/sceneformat`)

- `FogVolumeGridDoc` carries `path`, optional `format` (`vdb`, `raw_f32`, `raw_u16`, `raw_u8`; inferred as `vdb` for `.vdb` paths and `raw_f32` otherwise), optional `compression` (`none`, `gzip`, `zlib`; inferred from `.gz`/`.gzip` and `.zlib`/`.zz` on raw formats and rejected on `vdb`), optional `grid` (OpenVDB scalar grid name, rejected on raw formats), and `resolution` (`[X, Y, Z]`, required and capped at `MaxFogVolumeGridVoxels = 32_000_000` on raw formats, rejected on `vdb`).
- Density-grid fog volumes map onto the object's local `[-0.5, 0.5]^3` box (`shape` must be omitted or `box`). `temperatureGrid` and `flameGrid` require `densityGrid` (with matching `resolution` when both are raw), and `fire` requires `densityGrid` plus at least one of `temperatureGrid` or `flameGrid`.
- All four new fields participate in `Clone` and field-wise three-way `Merge`.

### Loading, alignment, and rendering (`pkg/scenemodel`)

- `LoadFogVolumeDensityGrid` caches decoded `*render3d.OpenVDBFile` handles by path within one load so a volume referencing `density`, `temperature`, and `flame` from the same `.vdb` archive parses the file once.
- When `densityGrid` comes from OpenVDB, `temperatureGrid` and `flameGrid` `.vdb` sources are densified over `densityGrid`'s active `OpenVDBBounds` via `DensifyFloat32(&densBounds)` so smaller active flame cores align voxel-for-voxel with density instead of stretching to the outer box. When both `temperatureGrid` and `flameGrid` are set, per-voxel `max(temperature, flame)` populates `FogVolumeDensityGrid.Temperature`.
- Raw `.vdb` densification uses `DensifyFloat32` directly (clamping negative/non-finite values to 0) rather than `DensifyFogVolumeDensityGrid`'s auto-normalizing min/max window so constant grids do not collapse to zero and scene-loaded grids match code-built `FogVolumeDensityGrid` values exactly.
- `scenemodel.Renderer` uploads each density-grid `FogVolume` once during `setupFogVolumes` (failing fast if `Device.SupportsTexture3D()` is false), binds the 3D texture during `uploadFogVolumes` without per-frame re-uploads, and closes every texture in `fogVolumeState.close()`.

### Tooling (`pkg/tooling/refs`, `pkg/tooling/assetcheck`)

- `refs.IsAssetPath` recognizes `.vdb`, and `refs.Scan` records `FieldFogVolumeGrid` references for `densityGrid.path`, `temperatureGrid.path`, and `flameGrid.path` on scene objects, overrides, and prefabs.
- `assetcheck` verifies file existence, Git LFS pointer status, and full grid decoding via `scenemodel.LoadFogVolumeDensityGrid`.

## Alternatives considered

1. **Auto-normalizing VDB values with `DensifyFogVolumeDensityGrid(nil, 0, 0)`**: normalizing each grid to `[0, 1]` by its own `[min, max]` range would bound all voxels to `[0, 1]`. Rejected because a uniform-density grid (`min == max`) collapses to zero, physical values above `1.0` are distorted, and a scene-loaded grid would not match an identical `FogVolumeDensityGrid` built in code.
2. **Adding a dedicated `FogVolumeGridResolver` interface on `scenemodel`**: a new resolver interface would mirror `LUTResolver` or `LightProbeGridResolver`. Rejected because `BytesResolver` is already implemented by `scenemodel.Assets` and used for binary assets (fonts, UV2 buffers), avoiding another resolver interface for callers to implement.
3. **Separate `volumeDomain` object attachment instead of extending `fogVolume`**: creating a new attachment alongside `fogVolume` and `smokeDomain` would keep `FogVolumeDoc` strictly analytic. Rejected because issue #4869 explicitly targets `FogVolumeDoc`, and density-grid volumes share transform, density, color, emission, anisotropy, and `FogVolumePass` back-to-front interleaving with analytic fog volumes.

## Consequences

- **Benefits**: Scene files can reference `.vdb` and raw/compressed 3D density, temperature, and flame grids directly; scene-file volumes render pixel-for-pixel identically to code-built `FogVolumeDensityGrid` volumes; missing or malformed grids fail cleanly in both `scenemodel.Build` and `assetcheck`.
- **Costs**: Density-grid fog volumes require `Device.SupportsTexture3D()` and allocate one static `FormatRGBA16Float` 3D texture (8 bytes/voxel) per volume on the renderer until `Close()`.
- **Verification**: `go tool nsgo test -race ./pkg/sceneformat ./pkg/scenemodel ./pkg/tooling/refs ./pkg/tooling/assetcheck`, `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, `GOOS=js GOARCH=wasm go build ./pkg/sceneformat ./pkg/scenemodel`, `bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-tree.ts`, `bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-format.ts`, and `go tool nsgo check`.
