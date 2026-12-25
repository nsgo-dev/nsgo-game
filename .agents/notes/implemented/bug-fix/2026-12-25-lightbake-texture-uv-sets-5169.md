# Agent Note: The path tracer reads each map at its own UVs

Status: implemented

## Problem

`scenemodel` gives every core map a UV set and an affine transform (`Material.SlotUVs`, `UVTransform`, `UVRotation`, `UVTexCoord`; see [per-slot UV transforms](../architecture/2026-12-22-render3d-uv-transforms-surface-maps-4265.md)), and the rasterizer draws them. `pkg/render3d/lightbake` copied only `UVTransform` and applied its scale and offset to the first UV set, so a texture turned by `KHR_texture_transform` or read from `TEXCOORD_1` was path-traced and baked in the wrong place (#5169).

## Decision

- **One rule for merging.** `lightbake.Material` has `UVTransform` (whose rotation and center now count), `UVSet` and `SlotUVs`, and `Material.textureUV` merges a slot with the material as `scenemodel.resolveMaterialSlotUVs` does: a slot transform that changes nothing takes the material's, and set 0 takes the material's set. Maps without a slot (clearcoat, sheen, transmission and the other lobes) take the material's.
- **The mapping belongs to the texture.** `cameraTex.uv` holds the set and the transform, `texCoord` carries the two raw UV sets of a hit, and `texCoord.sample` joins them, so every caller that samples through a `texCoord` is right without knowing about sets. A transform without rotation or center keeps the `uv*scale + offset` it had, so existing renders keep their bits.
- **The second set costs only those who use it.** Triangles record it in `cameraTriData.secondUVs` when a map of their material reads it. A mesh without a second set reads its first one, as the rasterizer does.
- **Triplanar materials ignore the slots and the rotation**, as the rasterizer's triplanar shader does.
- **Tangents follow the normal map's UV set.** glTF generates missing tangents for the texture coordinates of the normal texture. `tangentUVSet` picks that set for loading, LOD levels and morphs, and `meshKey.secondUVTangents` keeps one primitive's tangents for either set apart. A transform mirrors the tangent when its scale is negative and does not turn it, as in the rasterizer's standard path. An authored `TANGENT` is kept as written.
- **GPU paths.** Masks of the fragment traversal store UVs that already went through the base color's mapping. The RayQuery shader reads all maps of a triangle at one pair of UVs, so when the maps it reads share a mapping that scale and offset cannot express, the triangles carry mapped UVs; when they differ, the scene falls back to the CPU with the reason "maps read at different UVs". The wavefront mode reads only the base color and never falls back for it.
- **Baked UVs leave the material.** Where the loader puts the base color's transform into `Mesh.UVs` (skinned parts, and transmissive, lightmapped or toon ones on set 1), the maps that share it drop it as well. The rasterizer never applied it to them again, but the path tracer and `ExportGLB` would.

## Alternatives considered

- **Put mapped UVs into the mesh before tracing**: no change to the tracer. It works for one mapping per mesh only, and a material whose normal map and base color use different sets is the common case.
- **A UV set and a matrix per map in the RayQuery shader**: no CPU fallback for mixed mappings. It adds four vectors per material and two UVs per triangle to buffers every scene pays for, and to a shader close to its size limit. The fallback is correct, reported and rare, so this can follow when a scene needs it.

## Consequences

- Turned textures and `TEXCOORD_1` maps match between the rasterizer and the path tracer, and lightmaps bounce light off the right texels.
- [A UV set all maps share](2026-12-26-shared-uv-set-5170.md) draws on the standard path. A skinned part whose maps use different transforms, or a base color on set 1 with other maps on set 0, still loses the raw first set when the loader bakes the UVs (#5170).
- Testing: `map_uvs_internal_test.go` compares each map, the alpha mask on every GPU path and displacement with the same maps on a mesh whose UVs were mapped beforehand, and `slot_uv_tangents_test.go` checks the loader.
