# Agent Note: GridMap mirrored orientations, node-transformed tile parts, and scene grid map colliders

Status: implemented

## Problem

Three gaps kept modular 3D kits from working as authored (#4165):

- `world3d.GridMap` only had the 24 proper cube rotations, so a level could not place the mirror image of an asymmetric tile (a left-handed stair, a corner piece) without a second mesh in the library.
- `LoadMeshLibraryFromGLTF` turned every glTF node that has a mesh into its own tile and ignored node transforms, so a kit made of several nodes (a door frame with its door as a child, a part rotated or scaled in Blender) rendered every part at the tile origin and split one piece into several tiles.
- A scene object with `gridMap` drew its tiles but had no colliders; games had to call `GridMap.AddCollidersToWorld` themselves after `BuildPhysics`, outside the scene file.

This extends [scene GridMap references and 3D editor GridMap painting](./2026-11-25-world3d-gridmap-scene-and-editor.md) and [glTF, GridMap, and heightmap colliders](./2026-11-25-physics3d-gltf-gridmap-colliders.md).

## Decision

- **48 orientations (`pkg/world3d/gridmap.go`)**: orientations 0 to 23 stay the proper rotations in their old order; orientation `24+r` is rotation `r` applied after negating the tile's local X (`R_r * diag(-1, 1, 1)`). `GridOrientationCount` stays 24 because it is a stable exported constant; `GridOrientationMirrored` (24) and `GridOrientationCountWithMirrors` (48) are new. `GridOrientationIsMirrored`, `MirrorGridOrientation(orient, axis)` and the 48-entry `FindGridOrientation` / `RotateGridOrientation` keep handedness exact. `*.gridmap.yaml` accepts `orientation: 0..47`, and the editor's orientation keys rotate within the current handedness.
- **Winding**: a mirrored instance's transform has a negative determinant. `scenemodel` already flips the front face for such nodes, and `appendGLTFMeshTriangles` (physics) and the editor palette thumbnail swap triangle corners when the determinant is negative, so normals stay outward.
- **Tiles from top nodes (`NewMeshLibraryFromNodes`)**: each glTF node that no other node lists as a child becomes one tile keyed by its name, merged with every descendant mesh as `MeshTileDef.Parts`, each with the transform from the top node down to it. The top node's rotation and scale apply; its translation does not, because kit authors spread pieces apart in the authoring file only to see them. `Parts` is set only when a tile has more than one mesh or a non-identity transform, so single-mesh libraries keep their old shape. Bounds and the default collider box are the union of the transformed part bounds. A library with no nodes still makes one tile per mesh. Hierarchies with an out-of-range child, a node with two parents, or a cycle are rejected with a path into the document.
- **One library builder**: `sceneformat.GridMapMeshLibrary` adapts a parsed `gltf.Document` (with decompressed geometry) to `NewMeshLibraryFromNodes`, and both `scenemodel.Build` (rendering) and the physics builders use it, so drawn tiles and colliders cannot disagree.
- **Scene colliders (`ObjectDoc.GridMapColliders`, version 4)**: `boxes` adds the static bodies `GridMap.BuildStaticBodies` makes (the same merged boxes as `AddCollidersToWorld`), placed by the object's world pose with its absolute scale applied to the half extents, tagged with the object ID and exposed as `PhysicsScene.GridMapBodies3D`, `Physics3DWorld.GridMapBodies` and `scenemodel.Physics.GridMapBodies`. `mesh` adds one static triangle mesh of the tiles' glTF geometry, cells in `(y, z, x)` order. Omitted means no colliders; there is no `none` spelling, as every other optional enum in the scene format is spelled by omission. Bodies use the default friction and `LayerAll`.

## Alternatives considered

- **Bumping `GridOrientationCount` to 48**: one constant instead of two, but `apidiff` reports a value change of a stable constant, and code that sized `[GridOrientationCount]` tables for rotations would silently start indexing mirrors.
- **Keeping the top node's translation**: honours every glTF transform literally, but then each tile sits wherever the artist laid it out in the kit file, and every authored library would need its pieces moved back to the origin before export.
- **Keeping child mesh nodes as separate tiles as well as parts**: keeps grid maps that named child nodes loading, but the same geometry would then exist under two names with different origins, and painting the child tile would draw a fragment of a piece.
- **A `gridMapColliders: none` value**: matches the issue's wording, but adds a second spelling of the default that every merge, override and schema path has to treat as absent.
- **A dedicated collider component instead of an object field**: would allow layer and mask, but the colliders come from the grid map the object already names, like a CSG object's `collision`, and a component would need its own reference back to that file.

## Consequences

- **Benefits**: mirrored tiles render and collide correctly from one mesh; multi-node kit pieces render as one tile with parts where their nodes put them; a scene file alone gives a grid map level its static collision.
- **Costs**: a library that relied on a child node being its own tile loses that tile name; `game check` reports cells that name it. A tile with several parts draws one instance per part. The editor has no mirror key yet; a mirrored cell is set with `SetGridMapOrientation` or in the file. Grid map collider layer, mask and friction cannot be set from the scene yet. A part placed by a rotation reaches its scene node through a quaternion-to-matrix product and `Mat4.Decompose`, which Go fuses into multiply-adds on arm64 but not on amd64, so its exported node rotation can differ in the last bit between the two; the export golden (`buildCompositeExportScene`) therefore draws the grid map from a crate whose lid is only translated.
