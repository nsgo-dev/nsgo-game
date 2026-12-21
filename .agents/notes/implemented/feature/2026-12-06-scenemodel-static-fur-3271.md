# Agent Note: Static fur and hair strands scattered on scene meshes

Status: implemented

## Problem

Scene files had no way to attach hair, fur, grass tufts, or fuzzy strands to an object's mesh. `render3d.EmitFromMesh` fed particle emitters rather than scene geometry, `particles` trails built ribbons for moving particle histories, and `world3d` terrain foliage scattered whole meshes only over heightmaps. Authors and agents rendering YAML scenes headlessly had to fake fur with noise textures (flat silhouettes) or place hundreds of thin cylinders by hand (#3271).

## Decision

Version 2 and newer scenes add `fur` (`*sceneformat.FurDoc`) to `ObjectDoc` and `ObjectOverride`, valid only on objects that draw geometry (`mesh` or `model`/`modelMesh`, never combined with `gridMap`, `terrain` or `csg`). Validation runs in two layers matching `array`: `validateFur` checks parameter ranges (`count` in `1..200000`, positive finite `length`, `lengthVariation`/`droop`/`normalJitter` in `[0, 1]`, finite non-negative `rootWidth`/`tipWidth`, `segments` in `1..16` with `0` defaulting to `4`, and valid `rootColor`/`tipColor` via `core.ParseColor`) on both objects and overrides, while `checkModelRefs` enforces `mesh` or `model` on resolved objects. Version 1 scenes refuse `fur`, and `tools/gameschema` includes `fur` in `scene.v2.json`, `scene.v3.json`, and `scene.v4.json` while omitting it from `scene.v1.json`. Three-way merge uses `mergePtr[FurDoc]`, diffs compare YAML leaves, and static lightmap hashes include `FurDoc` when set.

`scenemodel.Build` generates each object's strands once in object-local space in `scatterFurStrands` (`pkg/scenemodel/fur.go`) after any `subdivide` and `deform`, collecting triangles from every drawable built for that object (or array copy, sharing strand slices across copies). Triangle areas, CDF binary search, barycentric root sampling, interpolated vertex normals, length variation, `normalJitter` hemisphere tilt, and parabolic `-Y` droop all run over `random.New(doc.Seed)` using FMA-free `internal/detmath` arithmetic — and `pkg/scenemodel/primitive.go` normalizes `latLong` normals without float32 FMA contraction so arm64 matches amd64's exact float32 normal bits (preserving existing GLB export goldens too) — so amd64 and arm64 produce bit-for-bit identical strand roots and polylines. The built `*scenemodel.Fur` is stored on `Built.Furs` and on the node under `scenemodel.FurAttachmentKey`.

`render3d` provides flat-slice `StrandSet`, `AppendStrandRibbons`, `AppendTransformedStrandRibbons`, `AppendStrandRibbonIndices`, `NewStrandRibbonMesh`, and `RenderStats.Strands`. `AppendTransformedStrandRibbons` transforms local polylines by the node's current world matrix and expands each polyline into indexed camera-facing ribbons in `MeshVertexStride` (32-byte `pos`, `normal`, `uv = (t, 0.5)`) layout using the same orthonormal camera axes and fallback chain as `particles/trail3d.go`.

`scenemodel.Renderer` (`pkg/scenemodel/renderer_fur.go`) allocates one `render3d.GPUMesh` (dynamic vertex buffer updated in `Prepare`, static index buffer) and a 256x1 sRGB linear-light gradient texture (`rootColor` to `tipColor`) per fur attachment on `handleEntry`. This reuses `Renderer`'s existing PBR, unlit, linear-HDR, fallback-UBO, and directional/spot/point shadow pipelines with zero new shaders: opaque draws bind the `CullNone` opaque pipeline with `PBRParams.W = 0` so grazing ribbons are never culled and root surface normals are never flipped, and shadow passes draw ribbons with `render3d.ShadowDoubleSided` whenever `castShadow` allows casting (and skip them for `castShadow: off`).

## Alternatives considered

### Dedicated vertex-color fur shader and pipeline

Expanding per-vertex RGBA colors into a custom 36-byte or 48-byte vertex format would avoid the 256x1 gradient texture, but would require duplicating the full scene PBR shader variants (lit, unlit, linear HDR, and uniform-buffer fallback with clustered lights, shadows, probes, fog, and tone mapping) plus custom shadow caster pipelines. Encoding the root-to-tip linear ramp in a 256x1 `RGBA8UnormSRGB` texture sampled by `uv.x = t` keeps the standard 32-byte `MeshVertexLayout`, halves per-frame vertex upload bandwidth, and inherits every lighting, shadow, fog, and tone-map path automatically.

### Generating non-indexed ribbon triangles per frame

Emitting 6 vertices per segment (`segments * 6`) instead of an indexed strip (`(segments + 1) * 2` vertices + static `segments * 6` index buffer) would avoid an index buffer, but writes 2.4x more vertex bytes every frame for 4-segment strands (76.8 MB vs 32 MB for 100k strands). Keeping a static index buffer uploaded once makes per-frame `Prepare` faster and cuts CPU-to-GPU transfer by more than half.

### Reusing `particles.EmitFromTriangles` directly

`particles.EmitFromTriangles` uses `math/rand` and standard float32 expressions that arm64 compiles with FMADD contraction, and exposes only flat face normals. A dedicated `internal/detmath`-backed area-weighted sampler driven by `random.Stream` guarantees bit-for-bit cross-architecture determinism and interpolates smooth vertex normals on curved meshes like spheres.

## Consequences

- `ObjectDoc` and `ObjectOverride` field counts in `TestMergeCoversAllDocumentFields` increase by 1, and `FurDoc` (11 fields) is guarded there as well.
- `scene.v2.json`, `scene.v3.json`, and `scene.v4.json` include `FurDoc`; `scene.v1.json` does not.
- `render3d.RenderStats` adds `Strands int`, accumulated by `Add` and printed in `Summary` when non-zero.
- `pkg/scenemodel/testdata/golden/fur_*.png` and `pkg/cutscene/testdata/golden/fur_actor_track_2s.png` lock the software GPU output for silhouette, gradient, depth occlusion, transforms, cutscene actor tracks, and `castShadow: off`.
- Dynamics/simulation, guide curves, and anisotropic hair shading remain out of scope for future issues; combing, masks, clumping and a strand-only visibility range arrive in [Fur grooming and a strand-only visibility range](./2026-12-21-fur-grooming-masks-visibility-4174.md).
