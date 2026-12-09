# Agent Note: Material file vertexColors in 3D

Status: implemented

## Problem

A material file's `vertexColors` was validated but did nothing (nsgo-dev/nsgo-game#3705). A glTF model's `COLOR_0` already drew without it (`Part.VertexColors`, #3195), so the only 3D geometry that carried colors and lost them was CSG: `loadCSGMesh` dropped `COLOR_0` from a `csg.mesh` operand, and `pkg/world3d/csg` had no per-vertex color to keep through the booleans. Primitive shapes have no vertex colors at all.

## Decision

- **CSG keeps colors.** The CSG vertex in `pkg/world3d/csg/bsp.go` ([Pure-Go BSP CSG evaluator](../architecture/2026-12-02-world3d-csg-bsp-1394.md)) carries a `tint`, one minus the linear RGBA color, in float32. The zero value is opaque white, so the 80-odd vertex constructors for primitives, polygons, text and shells need no change and produce white. `FromMesh` reads `LinearColors`, `interpolate` lerps the tint where faces are split, `flip` and `Transform` copy it, and `ToMesh` adds the tint to its weld key and returns `LinearColors` only when some vertex is not white. `SubMeshes` and `Result.Shade` carry the colors. A solid without colors welds on the same keys as before, so its mesh, its cache entry and its baked GLB are unchanged.
- **`loadCSGMesh` reads `COLOR_0`** into `LinearColors`, white for primitives without it, and returns none when no primitive has it.
- **The material decides whether CSG colors draw.** `Material.VertexColors` (from `vertexColors`) makes `csgObject` put the submesh's colors on `Part.VertexColors`; without it the colors are stripped from `Part.Mesh` too, since `deform` and the LOD builder treat `Mesh.LinearColors` as drawn colors. `meshKey.colors` keeps a colored and an uncolored submesh of the same CSG subtree from sharing a `MeshID`.
- **glTF models keep drawing `COLOR_0` regardless of the flag.** Making the flag gate them would change every existing model with `COLOR_0` and contradict glTF, where `COLOR_0` always multiplies the base color.

## Alternatives considered

- **Gate glTF `COLOR_0` on `vertexColors` too**: one rule for every geometry, but it changes how existing scenes with colored models render, which the issue rules out.
- **Store the color directly with a separate "has color" flag**: reads more plainly, but every vertex constructor in the package would then have to set white explicitly, and mixing colored and uncolored solids would need the flag merged on every split. The one-minus encoding makes white the zero value.
- **Draw CSG colors whenever an operand has `COLOR_0`**: matches how models behave, but an existing scene with a colored `csg.mesh` operand would start rendering differently; the material flag keeps old output byte for byte.

## Consequences

- **Benefits**: a blockout carved from a vertex-painted mesh keeps its paint where the mesh's faces survive, with `vertexColors: true` on its material.
- **Costs and known limits**: each CSG vertex is 16 bytes larger. `shell` builds new faces and so draws them white; `csg.EncodeGLB` (`game bake csg`) does not write `COLOR_0` yet, so a baked colored blockout loses its colors. The CSG cache keys a `csg.mesh` operand by its path, as before, so tests that give one path different contents call `ClearCSGCache`.

## Verification

`pkg/world3d/csg/vertex_colors_test.go` checks colors through union and subtract (interpolated on the colored solid, white elsewhere), through `SubMeshes` and `Shade`, and that white colors weld exactly as none. `pkg/scenemodel/material_vertex_colors_test.go` checks the mapping, the parts `Build` makes with and without the flag, byte-identical renders without it, the 64x36 golden `testdata/golden/material_vertex_colors_csg.png`, and that a model's `COLOR_0` draws the same with or without the flag.
