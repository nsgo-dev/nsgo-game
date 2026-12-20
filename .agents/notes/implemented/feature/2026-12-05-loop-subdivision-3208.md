# Agent Note: Loop subdivision for primitives and CSG roots

Status: implemented

## Problem

A scene could describe hard-surface geometry with a built-in `mesh` primitive or a CSG tree, but had no way to ask for a smoothed surface (#3208). An agent that writes scenes as text cannot hand-place thousands of vertices, so every round-ish shape was a sphere or capsule primitive, a faceted CSG solid, or a glTF modelled elsewhere. The first version of this change parsed a `subdivide` field that nothing read, moved no original vertex (so it was not Loop subdivision), and copied UVs and colors by a vertex numbering that welding had changed.

## Decision

`render3d.Mesh.Subdivide(levels)` (`pkg/mesh3d/subdivide.go`, surface in `internal/loopsubdiv`) implements Loop subdivision on triangle meshes, 1 to `MaxSubdivideLevels` (3) levels.

- **Topology after welding**: positions are welded on a 1e-5 grid (the grid `healTJunctions` in `pkg/world3d/csg/bsp.go` uses) before edges are built, so a flat-shaded primitive whose faces have their own vertices (`boxMesh`) is one connected surface. Between levels the welded indices are carried, not re-welded.
- **Rules**: an edge shared by exactly two triangles uses Loop's interior rules (Loop's beta for even vertices, 3/8 and 1/8 for edge points). Every other edge, open border, unhealed CSG seam (`ToMesh` skips healing above 50000 triangles) or non-manifold edge, is a crease with the boundary rules (3/4 and 1/8 for even vertices, the midpoint for edge points). A vertex on other than two creases, or where its two creases turn by more than 45 degrees, stays in place, so `plane` keeps its corners.
- **Face-varying attributes**: each triangle corner keeps an index into UV, UV2 and color arrays separate from the welded positions; an edge point of a triangle takes the midpoint of that triangle's two corner attributes. Output vertices are unique (position, attribute) pairs, so UV seams split and nothing else does. Normals are averaged over the welded surface, so the split box shades without seams; tangents are regenerated when the input had them.
- **Order contract**: each triangle becomes four in its place, so output triangle `i` lies in input triangle `i / 4^levels`. `scenemodel` relies on it to carry a CSG result's `MaterialIDs`.
- **Cap**: a result above `MaxSubdivideTriangles` (2^19) is refused with `ErrSubdivideTooLarge` before allocating. A 16128-triangle CSG sphere at level 3 (about one million triangles) took about 5 seconds to subdivide on a loaded machine. 2^19 admits up to 32768 input triangles at level 2 and 8192 at level 3, which covers every primitive (the sphere has 1024 triangles) and ordinary CSG blockouts.

`sceneformat` adds `ObjectDoc.Subdivide *SubdivideDoc{Levels}` (version 4) and `ObjectOverride.Subdivide *SubdivideOverride{Levels}`, where `levels: 0` in an override removes the inherited block, as `mesh: ""` does for `Mesh`. Validation is split by what each check can see: `validateModel` checks levels and refuses it with `model` (it also runs on override probes); `checkModelRefs` requires `mesh` or `csg` on whole objects only, since an override may set `subdivide` alone; `validateCSGChildren` refuses it on a CSG child, since only the root's result is drawn. Three-way merge goes through `mergePtr`, so differing changes on both sides are a conflict. An override that sets `subdivide` in a document below version 4 is refused even with `levels: 0`, which leaves the probe object without the block. `tools/gameschema` lists `Subdivide` among the version 4 fields, so only `scene.v4.json` offers it. `LightmapSceneHash` hashes the levels of a lightmap-static object that sets `subdivide`, since they change the baked geometry and UVs; objects without it hash as before.

`scenemodel` caches primitive geometry by `(name, levels)` and puts `levels` in the primitive `meshKey`. For a CSG root, `evaluateCSG` appends `subdivide` and the levels to the subtree hash after the whole subtree (a scene without `subdivide` keeps its key), subdivides the whole `csg.Result` before `SubMeshes`, so material boundaries stay joined, and keeps the unsubdivided mesh in `csgCacheEntry.collider` for `collision: true`. An `array` object builds its primitive once per copy through the same cache, so every copy shares one subdivided mesh. `BakeCSG` encodes the subdivided result. A cap error is a `*sceneformat.FieldError` at the object's `subdivide`.

## Alternatives considered

- **Weld positions and keep one attribute per welded vertex** (the first version): the simplest indexing, but a box's 24 vertices weld to 8 and each keeps one corner's UV, so every face but one samples the wrong texture region; any UV seam tears.
- **Subdivide each CSG submesh separately**: no `MaterialIDs` bookkeeping, but every material boundary becomes an open border, so the crease rule keeps those edges sharp and the parts pull apart visually where they meet.
- **Subdivide the CSG collider too**: one mesh for drawing and physics, but four to 64 times the collider triangles for a smoothing that matters to the eye, and the issue asks colliders to stay unchanged.
- **Re-weld positions at every level**: one code path, but the edge points are already shared by construction, so welding again only costs a map pass per level.
- **Accept `subdivide` on a CSG child and subdivide that child's solid before combining**: BSP on a dense smooth mesh is slow and the combine cuts sharp seams back in, so the result would not look subdivided; refusing it at the child's field points the author at the root.

## Consequences

- **Benefits**: `mesh: box` with `subdivide: {levels: 2}` draws a rounded blob and a subtracted box a soft-edged bowl, with materials, UVs and colliders behaving as without subdivision. Output is deterministic: no map iteration decides order.
- **Costs and known limits**: corner detection is a fixed 45 degree turn with no per-edge crease weights; Catmull-Clark, adaptive subdivision and subdividing glTF `model` objects are not supported. A baked `.glb` carries `extras.collider` on its single, subdivided mesh, so a project that loads the baked file's collider gets the subdivided triangles, unlike `Built.CSGColliders`. If authors hit the cap on real scenes, the cap or a level-3 performance budget needs revisiting.

## Verification

`go tool nsgo test ./pkg/render3d/ ./pkg/sceneformat/ ./pkg/scenemodel/` runs `TestSubdivide*`: tetrahedron positions match the reference (v/4 and (a+b)/4) to 1e-5, a split box is watertight with outward unit normals and UVs in range, a plane keeps its corners and border, open and non-manifold input subdivides, output is identical across runs, the shape and CSG caches distinguish levels, materials and collider triangle counts survive, `BakeCSG` reports 16x the triangles at level 2, and the cap is a `FieldError`; `subdivide_box_levels.png` and `subdivide_csg_bowl.png` are the golden renders of boxes at levels 0 to 3 and the bowl at levels 0 and 2. Related: [CSG scene format](../architecture/2026-11-29-csg-scene-format-1394.md), [Skinned Loop subdivision](./2026-12-07-subdivide-skinned-3602.md).
