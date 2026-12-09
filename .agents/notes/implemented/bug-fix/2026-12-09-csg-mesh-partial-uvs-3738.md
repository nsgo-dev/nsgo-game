# Agent Note: csg.mesh keeps authored UVs per primitive

Status: implemented

## Problem

Since [#3725](2026-12-09-csg-mesh-missing-uvs-3725.md), `loadCSGMesh` (`pkg/scenemodel/csg.go`) kept a `csg.mesh` file's UVs only when every triangle primitive had `TEXCOORD_0`, and otherwise dropped all of them so that `csg.FromMesh` box-projected the whole mesh. A file where only some primitives were unwrapped (detail parts with UVs, filler parts without) lost the authored UVs of the unwrapped parts, and their textures were box-projected instead (issue #3738).

## Decision

- `pkg/world3d/csg` exports `FromMeshPartialUVs(m, hasUV, matID)`. `hasUV` holds one flag per position; a vertex whose flag is set keeps `m.UVs`, and every other vertex takes `boxProjectUV(pos, faceNormal)`, the branch `FromMesh` takes for a mesh without UVs. `FromMesh` is `FromMeshPartialUVs` with a nil `hasUV`, so both share one projection and the per-face normal it needs, and the projected corners are bit-identical to those of the same mesh without UVs. A `hasUV` whose length is not the position count, or one given with a mesh that lacks a UV per position, is `ErrInvalidInput`.
- `loadCSGMesh` returns a `csgMesh{mesh, hasUV}`. It records per vertex whether its primitive has `TEXCOORD_0` (a zero UV is the placeholder otherwise). With no primitive textured the mesh has no UVs and `hasUV` is nil; with every primitive textured `hasUV` is nil; only a mixed file keeps it. `csgShape` calls `FromMeshPartialUVs`.
- CSG cache key: after the `uvs` section, a mixed file writes an `uvmask` section (count, then one byte per vertex). Without it, a mixed file would share its key with a file whose untextured primitives carry all-zero `TEXCOORD_0`, since both load to the same positions and UVs. Files with UVs on every primitive or on none write nothing new, so the keys pinned by `TestCSGMeshKeyWithoutAttributesIsUnchanged` and `TestCSGMeshKeyRecordsUVs` hold.

## Alternatives considered

- **Unweld the untextured primitives in `loadCSGMesh` and project there** — needs no new `csg` API and the key would cover the result through the UVs alone, but `boxProjectUV` and `planeFromPoints` are unexported, so `scenemodel` would carry a second copy of the projection whose axis choice must match `FromMesh` bit for bit, and every shared vertex of those primitives would be split per face.
- **Carry the flag on `render3d.Mesh`** — every user of `render3d.Mesh` (validation, upload, export, simplification) would have to learn a field only CSG input reads.
- **A NaN UV as the "no UV" marker** — no new API, but `Mesh.Validate` and other consumers treat NaN as invalid data, and the meaning would be invisible at the call site.

## Consequences

- **Benefits**: a partly unwrapped `csg.mesh` keeps its authored UVs where it has them and maps the rest as a file without UVs would. Other code that builds CSG solids from meshes with partial UVs can use `FromMeshPartialUVs`.
- **Costs and known limits**: `FromMeshPartialUVs` is new API in an experimental package. The flag is per vertex, so a vertex shared by a textured and an untextured triangle cannot exist in `loadCSGMesh`'s output (indices stay within a primitive) but could in a caller's own mesh, where it keeps its UV in both. Mixed files hash one more byte per vertex.

## Verification

`TestFromMeshPartialUVs` (`pkg/world3d/csg/partial_uvs_test.go`) requires that on a box whose +X vertices are flagged, every flagged corner has the UV `FromMesh` keeps and every other corner the UV `FromMesh` projects for the box without UVs, compared exactly; that a nil and an all-false `hasUV` match `FromMesh` with and without UVs; and `ErrInvalidInput` for a short `hasUV`, a `hasUV` without UVs and an invalid mesh. `TestCSGMeshPartialUVs` (`pkg/scenemodel/csg_mesh_uv_test.go`) builds a unit box file whose second primitive lacks `TEXCOORD_0` and requires half the corners to keep the file's UVs and the other half to equal exactly those of the same file without `TEXCOORD_0`; it fails on main with 0 kept and 72 projected. `TestCSGMeshKeyRecordsPartialUVs` (`pkg/scenemodel/csg_mesh_key_test.go`) requires a mixed file's key to differ from that of the file with all-zero UVs on its second primitive and of the file without UVs; on main it shares the latter's key.
