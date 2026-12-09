# Agent Note: CSG cache key hashes a csg.mesh operand's normals and UVs

Status: implemented

## Problem

The CSG evaluation cache key (`hashCSGSubtree` in `pkg/scenemodel/csg.go`) hashed a `csg.mesh` operand's positions, indices and, since #3714, its `COLOR_0`, but not its normals or texture coordinates, which `csg.FromMesh` also carries into the result (nsgo-dev/nsgo-game#3719). Editing only the `NORMAL` or `TEXCOORD_0` of the file a `csg.mesh` names, by re-unwrapping it or changing its smoothing while a live preview or hot reload rebuilds the scene, reused the cached result, so the old shading or texture mapping kept drawing until the process restarted or called `ClearCSGCache`.

## Decision

- After the colors, the key appends the string `normals`, the normal count and each normal's three float32 components when some normal of the loaded mesh is not zero, and the string `uvs`, the UV count and each UV's two components when some UV is not zero, with the same `writeStringHash`/`writeUint32Hash`/`writeFloat32Hash` helpers as the rest of the key. The values are the ones `loadCSGMesh` hands to `csg.FromMesh`, normals already transformed into the file's root space.
- `loadCSGMesh` fills a missing `NORMAL` or `TEXCOORD_0` with zeros, so an all-zero attribute and a missing one give the same `FromMesh` input and the same result. Writing nothing for all-zero data keeps the key of a mesh without normals and UVs byte for byte the one it had before.
- `TestCSGMeshKeyWithoutColorsIsUnchanged` pinned the key of a box that has normals and UVs, which this change moves on purpose; it becomes `TestCSGMeshKeyWithoutAttributesIsUnchanged`, which pins the key of the same box encoded without normals and UVs to the value it has on main (the same value, since main hashed neither).
- `docs/en/world3d.md` and `docs/zh/world3d.md` say the key covers each `csg.mesh` file's positions, triangles, normals, texture coordinates and `COLOR_0`.

## Alternatives considered

- **Always hash normals and UVs**: one code path, but it moves the key of every mesh, including those without the attributes, which the issue asks to avoid where easy.
- **Have `loadCSGMesh` report which attributes the file has and hash on that**: the same keys for real files, but it needs a second return value or a wrapper type for a distinction that changes nothing in the result.
- **Hash the file's bytes**: catches every edit at once, but moves every key and makes the key depend on encoding details (padding, accessor order) that do not change the result.

## Consequences

- **Benefits**: re-unwrapping or re-smoothing a `csg.mesh` file draws the new UVs or normals on the next build.
- **Costs and known limits**: every cached entry of a `csg.mesh` with normals or UVs gets a new key once; the cache is in-memory only, so this costs at most one rebuild per process. A mesh with many vertices hashes five more float32 values per vertex. Skipping all-zero UVs relies on `loadCSGMesh` zero-filling a missing `TEXCOORD_0`; if it ever left UVs empty so `csg.FromMesh` falls back to its planar projection, an all-zero `TEXCOORD_0` and a missing one would give different results and the key would need to record which one the file has.

## Verification

`TestCSGRebuildsWhenMeshNormalsOrUVsChange` (`pkg/scenemodel/material_vertex_colors_test.go`) builds a `csg.mesh` unit box, rewrites the same file with only its normals (all `+Y`) or only its UVs (all `(0.25, 0.75)`) changed, builds again without clearing the cache, and requires every vertex of the result to carry the new values; both cases fail before this change. `TestCSGMeshKeyWithoutAttributesIsUnchanged` (`pkg/scenemodel/csg_mesh_key_test.go`) pins the key of a `csg.mesh` operand without normals, UVs or colors to its value before the change.
