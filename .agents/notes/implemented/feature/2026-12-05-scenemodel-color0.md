# Agent Note: Preserve glTF COLOR_0 in scene model parts

Status: implemented

## Problem

The glTF loader decoded `COLOR_0`, but `scenemodel.Build` discarded it while converting primitives into parts. Renderers using a colored vertex pipeline could not obtain authored values from a built scene. This is the data half of #3195; drawing the colors in `scenemodel.Renderer` is still open there.

## Decision

Copy primitive colors into an exported `Part.VertexColors` slice holding one linear RGBA value per vertex of `Part.Mesh`, or nil when the primitive has no `COLOR_0`. The slice is `[]math3d.Vec4`, the type `render3d.ColoredMesh.Colors` takes, so a renderer can upload it next to the mesh without converting it.

`Part.Mesh` does not always keep the primitive's vertex list. A primitive without normals is flat-shaded into one vertex per triangle corner (`flatShaded`), and a lightmap sidecar with per-corner UV2 expands an indexed mesh the same way (`expandMeshWithCornerUV2`). Both read the corners through the mesh's indices (or, without indices, its whole triangles' vertices), so `cornerColors` reads the colors through the same indices just before each expansion. `primitiveMesh` returns the colors next to the mesh and checks that the counts match, and `Build` tests check that every vertex carries its glTF vertex's color for lists, strips, flat shading and the sidecar expansion.

## Alternatives considered

1. Reparse the source glTF document in each renderer. This duplicates loading work and breaks consumers that only retain a `Built` scene.
2. Store the colors in `render3d.Mesh.Colors`. That field is `[]core.Color`, while the colored pipeline's `ColoredMesh` takes `[]math3d.Vec4`, and colors on `Part.Mesh` would also have to survive every other place that copies or rebuilds meshes (LOD levels, colliders, uploads). A separate part field keeps the change local to the glTF path.
3. Leave the copy in primitive vertex order. It breaks as soon as a primitive has no normals or a sidecar expands it, since the arrays no longer line up.

## Consequences

Scene model consumers can upload `COLOR_0` without parsing the source model again, and its length always equals `len(Part.Mesh.Positions)` when present. `PartLOD` meshes of coarser LOD levels carry no colors. `scenemodel.Renderer` still draws with the uncolored mesh pipeline, so vertex-painted models render with their material color until the renderer side of #3195 lands.
