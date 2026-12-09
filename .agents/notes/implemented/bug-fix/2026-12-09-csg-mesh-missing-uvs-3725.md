# Agent Note: csg.mesh without TEXCOORD_0 is box-projected

Status: implemented

## Problem

`csg.FromMesh` (`pkg/world3d/csg/bsp.go`) box-projects UVs when a mesh has no UVs (`len(m.UVs) != len(m.Positions)`), but `loadCSGMesh` (`pkg/scenemodel/csg.go`), which flattens the glTF file a `csg.mesh` names, appended a UV for every vertex, zero when the primitive had no `TEXCOORD_0` (nsgo-dev/nsgo-game#3725). `FromMesh` therefore always saw UVs, and a `csg.mesh` from a file without UVs drew a textured material as the color of the texel at (0, 0), while faces from the other operands of the same boolean were mapped. #3724 skipped all-zero UVs in the CSG cache key because of that zero fill, which this change makes wrong.

## Decision

- `loadCSGMesh` tracks whether every triangle primitive it flattens has `TEXCOORD_0`, the way it tracks `COLOR_0`, and returns no UVs when one does not, so `FromMesh` box-projects the whole operand. A file whose primitives all have `TEXCOORD_0` keeps its UVs as before. [#3738](2026-12-09-csg-mesh-partial-uvs-3738.md) narrows this: a file where only some primitives have `TEXCOORD_0` keeps theirs and box-projects only the others.
- The cache key writes the `uvs` section whenever the loaded mesh has UVs, all-zero ones included, since all-zero UVs now draw differently from missing ones. A file without UVs still writes nothing, so its key is unchanged; a file with UVs that are not all zero keeps the key #3724 gave it. Normals keep the all-zero rule: `FromMesh` replaces a zero normal with the face normal exactly as it does a missing one.
- `docs/en/world3d.md` and `docs/zh/world3d.md` say when a `csg.mesh` keeps its UVs and that it is box-projected otherwise.

## Alternatives considered

- **Box-project only the primitives without `TEXCOORD_0`**: keeps the UVs of the primitives that have them, but `FromMesh` projects per face, by the face normal, and `loadCSGMesh` works per vertex before any face exists; doing it right needs a per-vertex "no UV" marker through `render3d.Mesh` and `FromMesh`. A file that mixes primitives with and without UVs is rare, and the issue's proposal accepted dropping them; [#3738](2026-12-09-csg-mesh-partial-uvs-3738.md) later does it with a per-vertex flag passed to `csg.FromMeshPartialUVs`.
- **Keep the zero fill and project in `scenemodel`**: duplicates `boxProjectUV`, which is unexported in `csg`.

## Consequences

- **Benefits**: a textured `csg.mesh` from a file without UVs shows the texture, mapped the way the other CSG operands are.
- **Costs and known limits**: in a file where only some triangle primitives have `TEXCOORD_0`, those primitives lost their UVs and were box-projected too, until [#3738](2026-12-09-csg-mesh-partial-uvs-3738.md). Files with all-zero `TEXCOORD_0` get a new cache key once (the cache is in-memory only).

## Verification

`TestCSGMeshUVs` (`pkg/scenemodel/csg_mesh_uv_test.go`) builds a `csg.mesh` unit box from a file without `TEXCOORD_0`, from one with a second primitive also lacking it, and from one with it, and requires box-projected UVs on every triangle corner of the first two and the file's own UVs on the third; the first two fail before this change. `TestCSGMeshWithoutUVsDrawsTexture` draws a flat slab from a file without UVs with a checker material on the software GPU and requires both checker colors on its top; before this change the top is one color. `TestCSGMeshKeyRecordsUVs` (`pkg/scenemodel/csg_mesh_key_test.go`) pins the key of a box with `TEXCOORD_0` to its value before the change and requires all-zero and missing UVs to get different keys (they shared one before), and `TestCSGMeshKeyWithoutAttributesIsUnchanged` still pins the key of a file without normals, UVs or colors.
