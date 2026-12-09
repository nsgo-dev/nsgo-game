# Agent Note: csg.EncodeGLB writes COLOR_0 for materials that draw vertex colors

Status: implemented

## Problem

`csg.EncodeGLB` (`pkg/world3d/csg/glb.go`), which `scenemodel.BakeCSG` and `game bake csg` use, wrote POSITION, NORMAL and TEXCOORD_0 only (nsgo-dev/nsgo-game#3715). Since #3712 a CSG result carries per-vertex colors from a `csg.mesh` operand (`Mesh.LinearColors`), and a scene draws them on a part whose material sets `vertexColors: true`, so baking such an object dropped its colors and the baked asset no longer looked like the object it replaced.

In a scene, CSG colors draw only under that flag, while a glTF model's `COLOR_0` always draws (and glTF viewers multiply `COLOR_0` into the base color unconditionally). Writing every result's colors would therefore make a baked object whose material does not set `vertexColors` look different from the CSG it replaces, in the engine and in other viewers.

## Decision

- `csg.GLBMaterial` has a new field `VertexColors`. When it is set and the result carries `LinearColors`, `EncodeGLB` writes that material's submesh colors as `COLOR_0`, a float `VEC4` accessor of linear RGBA, on its primitive. Other materials' primitives get no `COLOR_0`.
- `BakeCSG` sets `VertexColors` from the scene material's `Material.VertexColors`, so the baked model draws the colors exactly where the CSG part drew them.
- A result without `LinearColors`, or with no material setting `VertexColors`, encodes byte for byte as before: no accessor, buffer view or attribute is added.
- `internal/glb` has `BufferBuilder.AddVec4` for the accessor, alongside `AddVec2`, `AddVec3` and `AddQuats`.
- `docs/en|zh/world3d.md` and `docs/en|zh/cli.md` describe the colors `game bake csg` keeps.

## Alternatives considered

- **Write `COLOR_0` whenever the result has colors**: simplest, but a colored operand under a material without `vertexColors` draws white in the scene and would draw colored once baked, and in every glTF viewer.
- **A single `GLBOptions.VertexColors` switch**: one flag for the whole result, but a CSG object can mix materials with and without `vertexColors`, and the scene decides per part, so the flag belongs on the material.
- **Skip `COLOR_0` on a flagged submesh whose colors are all white**: saves a few bytes, but white multiplies to the same color, and writing it keeps the output a plain function of the flag.

## Consequences

- **Benefits**: baking a vertex-painted blockout keeps its paint where the scene drew it.
- **Costs and known limits**: a flagged primitive's `COLOR_0` adds 16 bytes per vertex. Faces from operands without colors are written opaque white, as the scene draws them.

## Verification

`pkg/world3d/csg/glb_vertex_colors_test.go`: colors of a material with `VertexColors` round-trip through `gltf.Load` value for value and hold both ends of the red-to-blue box, a material without it gets no `COLOR_0`; a colored result whose materials do not set the flag encodes exactly as the same result without colors, the flag changes nothing on a result without colors, and the encoding of an uncolored box is pinned to the hash it had before the change. `TestBakeCSGWritesVertexColors` (`pkg/scenemodel/material_vertex_colors_test.go`) bakes the colored scene with and without `vertexColors: true` and checks the baked `COLOR_0`.
