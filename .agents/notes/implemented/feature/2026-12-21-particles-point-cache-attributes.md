# Agent Note: Per-point colour/UV and .pcache point-cache emission shapes

Status: implemented

## Problem

3D points shapes in `pkg/particles` carried only positions and optional normals (`shape3DPointsData` in `pkg/particles/features3d.go`), and mesh-surface emission used flat face normals only (`MeshSurface3D.sample`). Baked point caches, Unity VFX Graph's `.pcache` and Houdini point exports, store per-point colour and UV as well, so effects such as a character dissolving into embers that keep its albedo had to be flattened to positions and could not be loaded from a file at all (#4136).

## Decision

- **Point attributes on the points shape**: `shape3DPointsData` gains `colors`, `uvs` and `cachePath`. `PointCloud3D(PointCache)` builds the shape (dropping non-finite positions, ignoring an attribute slice whose length differs from the positions, as `PointsWithNormals3D` already does for normals), and `PointCacheShape3D(path, pc)` adds the serializable reference. Accessors `PointColors`, `PointUVs` and `PointCachePath` sit beside `Points` and `PointNormals`.
- **Colour is a per-particle start colour**: `Shape3D.sampleWithPoint` draws exactly like `Shape3D.sample` and also returns the chosen point's index. The point colour goes into the per-particle `startColor`/`colorMode` columns that `StartColor` and `EmitParams3D.Color` already use: alone it becomes a multiply start colour, with `StartColor` it multiplies the sampled colour, and an `Emit` colour override still replaces both. Every step multiplies the colour-curve (or `Color`) result and alpha by it before `ReduceFlashes`, so a white base gives exactly the point colour at spawn and `ColorCurve` still fades it. Because `GPUEmitter3D` spawns through a CPU `Emitter3D` and uploads those columns, the compute pass applies point colours with no shader change. A separate optional `pointUV` column is allocated the first time a points shape with UVs spawns, moved by both swap-removal paths and grown by `ensureCap`.
- **UV is reported, not rendered**: `Particle3D.PointUV` carries the point's UV. The GPU instance layouts (`StepInstance`, the 56-byte flipbook and 84-byte mesh strides shared with `render3d`) are unchanged.
- **`.pcache` reader**: `ParsePointCache` (`pkg/particles/pointcache.go`) reads Unity's ascii and `binary_little_endian` 1.0 forms with `float`, `int` and `uchar` properties, maps `position`, `normal`, `color` (`r g b [a]` or `x y z [w]`) and `uv` (`x y` or `u v`), skips other properties, normalises `uchar` to [0, 1] and refuses partial vectors, non-finite values, zero elements and bodies that do not match the element count. Element counts are bounded by the body length before any allocation.
- **File reference**: the 3D shape document gains `colors`, `uvs` and `pointCache` (project-relative, like `meshPath`). A `pointCache` shape saves back as the reference only. `UnmarshalConfig3D*` keep the path unresolved; `ResolvePointCaches3D(cfg, read)` loads every unresolved cache in the shape and sub-emitters (copying `SubEmitters` so the caller's slice is untouched, and reading each path once). `LoadConfig3DFS`, `LoadConfig3DFile`, `scenemodel.Assets.Particles3D`, `sceneformat`'s particle loader, cutscene timelines and `NewEffectPlayer` (through the new `EffectFiles.ReadFile`) call it, so a missing or broken cache is a load error naming `shape.pointCache` rather than an emitter that silently spawns at its origin.
- **Shape transform survives resolution**: `ResolvePointCaches3D` swaps in only the points data, so a `pointCache` shape keeps its `offset`, `rotation`, `scale` and `emitFrom`, and loader errors are located at the `shape.pointCache` line.
- **Smooth mesh emission**: `NewMeshSurface3DWithNormals(positions, normals, indices)` builds a `mesh3d.MeshSurfaceSampler` from a mesh with normals and emits along its `SmoothNormal` (the face normal where the interpolation is degenerate); it falls back to `NewMeshSurface3D` when the normals do not match or the mesh fails `mesh3d.Mesh.Validate`. Both samplers draw the same random numbers, so positions are unchanged for a given seed. `render3d.EmitFromMesh` keeps flat normals.
- **Project tooling**: `game check` (`assetcheck`) resolves every 3D particle definition's point caches against the project, and `game assets pipelines` loads definitions through the project file system so caches resolve against the project directory rather than the working directory.

## Alternatives considered

### Replace the particle colour with the point colour at spawn only

Writing the point colour into `e.color` at spawn and letting the step overwrite it loses the colour on the first step, because every step kernel recomputes colour from `ColorCurve` or `Color`. Treating the point colour as a multiplier kept for the particle's life is what makes the ember effect keep its albedo while a curve fades it.

### A separate tint column

A dedicated per-particle tint multiplied after the colour mode works on the CPU but not on `GPUEmitter3D`, whose compute pass knows only the uploaded start colour and mode, so GPU emitters would have had to refuse point colours. Folding the point colour into the existing start colour reuses the columns, the step code and the GPU upload.

### Point textures (RGBA float position, normal and colour textures)

Houdini and Unreal bake point attributes into EXR or HDR float textures. Reading them needs an EXR decoder, which the module does not have and the issue allowed as an alternative ("and/or"), so this change reads `.pcache` only; a texture reader can produce the same `PointCache` later.

### Resolve `pointCache` inside `UnmarshalConfig3DYAML`

The decoder sees bytes only and has no asset root. Resolving there would need a global file system or an options struct; an explicit resolver called by every loader that knows its assets keeps the decoder pure and mirrors how scene loaders already read referenced files.

## Consequences

- **Benefits**:
  - Baked point caches with positions, normals, colours and UVs load from `.pcache` files referenced by particle definitions and round-trip byte for byte.
  - Spawn positions, velocities and lifetimes are unchanged for existing points and mesh shapes and remain deterministic per seed: colours and UVs are looked up by the index the existing draw already picks.
- **Costs**:
  - Emitters whose shape has colours run the general step kernel, as `StartColor` emitters already do.
  - Callers that decode particle bytes themselves must call `ResolvePointCaches3D`; otherwise a `pointCache` shape has no points and emits at the origin.

## Verification

- `ubuild mise exec go@1.27.5 -- go tool nsgo test` on `./pkg/particles/`, `./pkg/sceneformat/`, `./pkg/cutscene/`, `./pkg/scenemodel/`, `./pkg/tooling/assetcheck/`, `./pkg/mesh3d/` and `./internal/gamecli/`, including `TestEmitter3DPointColorsAndUVs`, `TestGPUEmitter3DPointColorsMatchCPU`, `TestLoadConfig3DFSPointCacheKeepsShapeTransform`, `TestLoadConfig3DFSResolvesPointCacheAndRoundTrips`, `TestMeshSurface3DWithNormalsInterpolates`, `TestCheckReportsMissingParticles3DPointCache`, `TestAssetsPipelinesResolvesPointCachesAgainstTheProject` and `FuzzParsePointCache` (listed in the nightly fuzz matrix).
- `go run ./tools/gameschema -check` after regenerating `docs/public/schemas/particles3d.v1.json` and `pkg/jsonschema/schemadocs/docs.json`.
