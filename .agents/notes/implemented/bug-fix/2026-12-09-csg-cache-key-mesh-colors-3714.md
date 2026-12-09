# Agent Note: CSG cache key hashes a csg.mesh operand's vertex colors

Status: implemented

## Problem

Since #3712 a `csg.mesh` operand keeps its glTF `COLOR_0` through the booleans, and a part whose material sets `vertexColors: true` draws them. The CSG evaluation cache key (`hashCSGSubtree` in `pkg/scenemodel/csg.go`) hashed a mesh operand's positions and indices but not its colors (nsgo-dev/nsgo-game#3714). Repainting only the colors of the file a `csg.mesh` names, for example in a DCC tool while a live preview or hot reload rebuilds the scene, reused the cached result, so the old colors kept drawing until the process restarted or called `ClearCSGCache`. A scene whose operand gained or lost `COLOR_0` at the same path hit the stale entry too, which is why `csgVertexColorAssets` in the tests cleared the cache.

## Decision

- When the loaded mesh has `LinearColors` (`loadCSGMesh` returns them only when some primitive has `COLOR_0`), the key appends the string `colors`, the color count and each color's four float32 components after the indices, with the same `writeStringHash`/`writeUint32Hash`/`writeFloat32Hash` helpers as the rest of the key.
- A mesh without colors writes nothing more, so its key is byte for byte the one it had before, and existing cache entries keep their keys.
- `csgVertexColorAssets` no longer clears the cache: colored and uncolored contents at one path now have different keys, so `TestBuildCSGVertexColors` exercises the fix as it runs its cases in order.
- `docs/en/world3d.md` and `docs/zh/world3d.md` say the key covers each `csg.mesh` file's positions, triangles and `COLOR_0`.

## Alternatives considered

- **Hash the file's bytes**: catches every edit at once, but it moves the key of every existing colorless mesh, which the issue rules out, and makes the key depend on encoding details (padding, accessor order) that do not change the result.
- **Always hash colors, white when absent**: one code path, but again it moves every colorless mesh's key.

## Consequences

- **Benefits**: repainting a `csg.mesh` file draws the new colors on the next build.
- **Costs and known limits**: the key still leaves out the operand's normals and UVs, which `csg.FromMesh` also keeps, so editing only those still reuses a stale result; hashing them would move every existing key, so it is left to its own change.

## Verification

`TestCSGRebuildsWhenMeshColorsChange` (`pkg/scenemodel/material_vertex_colors_test.go`) builds the red-to-blue box, repaints the same file green and builds again without clearing the cache, and requires green vertex colors; it fails before this change, as does the `uncolored mesh with vertexColors` case of `TestBuildCSGVertexColors`. `TestCSGMeshKeyWithoutColorsIsUnchanged` (`pkg/scenemodel/csg_mesh_key_test.go`) pins the key of a CSG subtree with a colorless `csg.mesh` operand to the value it had before the change.
