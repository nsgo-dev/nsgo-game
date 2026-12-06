# Agent Note: CSG shading normals and crease-angle normal generation

Status: implemented

## Problem

CSG shape generators in `pkg/world3d/csg` hard-code their own per-vertex normals (`polygon` extrusions are always faceted across their profile; round primitives are always smooth; booleans interpolate split normals), giving scene authors no way to smooth lathed/extruded profiles or produce deliberately flat-shaded low-poly solids. Meanwhile, `render3d.Mesh.GenerateNormals(smooth, angle)` left its `angle` crease threshold unimplemented and `pkg/scenemodel/build.go` kept a private `flatShaded` helper for unnormalled glTF primitives (#3196).

## Decision

- `render3d.Mesh.GenerateNormals(smooth bool, angle float32)` owns both flat unsharing and crease-angle smoothing:
  - When `smooth` is false, it unrolls every triangle into three unshared corner vertices carrying the float64-computed unit face normal (with `+Y` fallback on degenerate triangles) and all existing per-vertex attributes (`UVs`, `Colors`, `Tangents`, `UV2s`), setting `Indices = nil`. `pkg/scenemodel/build.go`'s `flatShaded` delegates directly to `GenerateNormals(false, 0)`.
  - When `smooth` is true, `angle` is the crease threshold in radians (`0` or `>= pi` smooths across all incident faces without splitting; negative or non-finite values return `ErrInvalidMesh`). Vertex positions are welded via a `1e5`-quantized grid (matching `pkg/render3d/toon.go` and `pkg/world3d/csg/bsp.go`, with exact float32-bit fallback when `|coord| > 1e12`). For each triangle corner, area-weighted face normals of incident triangles at that position within `angle` radians (`cos(min(angle + 1e-5, pi))`) are accumulated in float64 and normalized; vertices are then deduplicated by `(pos, normal, uv, color, tangent, uv2)` into an indexed mesh so UV seams and extended attributes stay intact while faces across a UV seam still share the same smoothed normal.
- `pkg/world3d/csg` adds `ShadingMode` (`ShadingAuto`, `ShadingFlat`, `ShadingSmooth`), `DefaultSmoothAngle = 30`, `ParseShadingMode`, and `Result.Shade(mode, angleDeg)`:
  - `ShadingAuto` returns the `Solid.ToMesh()` result untouched so existing meshes, CSG cache keys, lightmap hashes, and baked GLBs stay byte-identical.
  - `ShadingFlat` calls `GenerateNormals(false, 0)` and fills sequential indices `0..N-1` to preserve `Result`'s invariant (`len(Mesh.Indices) == 3 * len(MaterialIDs)`).
  - `ShadingSmooth` calls `GenerateNormals(true, math3d.DegToRad(deg))` (defaulting to 30° when `deg <= 0` or non-finite, clamped to 180°) and preserves `MaterialIDs` order.
- `pkg/sceneformat.CSGDoc` adds `Shading string` (`auto|flat|smooth`) and `SmoothAngle *float32` (`(0, 180]`, default 30 via `EffectiveSmoothAngle`). Pointer representation distinguishes omitted `smoothAngle` from explicit `0` (which is refused by both `sceneformat.Validate` and the JSON Schema `exclusiveMinimum=0,maximum=180`). Both fields are validated for enum/range in `validateCSG` and refused on non-root CSG nodes (children of a CSG combiner) in `validateCSGChildren` with exact `*sceneformat.FieldError` paths, which `game check` (`pkg/tooling/assetcheck`) automatically reports with file, line, column, and object ID.
- `pkg/scenemodel/csg.go` (`hashCSGSubtree`) and `pkg/sceneformat/lightmap_hash.go` (`hashCSGForLightmap`) hash `Shading` and (when `"smooth"`) `EffectiveSmoothAngle()` only when `EffectiveShading() != "auto"`, keeping existing hashes unchanged for scenes that omit `shading` or write `shading: auto`.

## Alternatives considered

- **Reject non-root `shading`/`smoothAngle` only in `game check` (like `CSGDoc.Op`)**: `Op` kept `sceneformat.Validate` permissive because existing scenes already wrote `op: union` on root combiners (see [2026-12-04-csg-op-root-and-first-child.md](../bug-fix/2026-12-04-csg-op-root-and-first-child.md)). `shading` and `smoothAngle` are new fields with no legacy scenes, and validating root-only placement in `sceneformat.Validate` gives both runtime callers (`Parse`/`Resolve`) and `game check` one authoritative field-path error.
- **Connected-component smoothing groups instead of per-corner angle gather**: Connected components chain transitively around small-step surfaces (like a bevel or a cone apex), merging faces whose direct dihedral angle exceeds `smoothAngle`. Per-corner reference-face gather only averages faces directly within `smoothAngle` of the corner's own face normal, keeping sharp creases intact while still producing identical normals across smooth profile rings.
- **Take `angle` in degrees in `render3d.Mesh.GenerateNormals`**: Every existing angle parameter in `pkg/render3d` (`FOVY`, `InnerConeAngle`, `OuterConeAngle`, `Rotation`, `DragRotate`) is in radians. Keeping `GenerateNormals` in radians and accepting degrees at the YAML (`smoothAngle`) and `csg.Result.Shade(..., angleDeg)` boundaries matches package conventions without ambiguity.

## Consequences

- Scene authors can smooth lathed vases, swept paths, and extruded profiles or force flat low-poly shading on round CSG primitives with one `shading` field and optional `smoothAngle`, reflected in both live renders and `game bake csg` GLBs.
- Existing scenes omitting `shading` keep byte-identical meshes, CSG cache hashes, lightmap hashes, and GLBs.
- `render3d.Mesh.GenerateNormals(false, _)` now unrolls indexed meshes to unshared corners (`Indices = nil`), and `GenerateNormals(true, angle)` outputs an indexed mesh that may have more vertices than the input when creases split or fewer when previously duplicated smooth vertices weld.
- See [2026-11-29-code-built-meshes-1395.md](../architecture/2026-11-29-code-built-meshes-1395.md), [2026-11-29-csg-scene-format-1394.md](../architecture/2026-11-29-csg-scene-format-1394.md), and [2026-12-02-world3d-csg-bsp-1394.md](../architecture/2026-12-02-world3d-csg-bsp-1394.md) for the base mesh and CSG architecture.
