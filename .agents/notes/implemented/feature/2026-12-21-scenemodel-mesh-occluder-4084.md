# Agent Note: Occlusion-only mesh occluders

Status: implemented

## Problem

An object's occluder was either the geometry it draws (`mode: model`) or one box (`mode: box`), as [scene3d-lod-occluders](2026-11-25-scene3d-lod-occluders.md) set up. Buildings, cliffs and large props are occluded with a cheap proxy kept inside the detailed mesh, because the visible mesh is too costly to rasterize as an occluder and one box is too coarse for L-shaped or hollow shapes. A proxy could only be a visible child object, drawn every frame, and hiding it also turned its occlusion off (#4084).

## Decision

- **Format**: version 4 adds `occluder: {mode: mesh, model: <file>, node: <name>}` to `sceneformat.OccluderDoc`. `node` alone takes the node from the object's own `model`; `model` alone takes every node of that file's scene. `model` and `node` are refused with the other modes, and `center` and `size` with `mesh`. `checkModelRefs` refuses a `node` with neither file nor own model, and a `model` that is the object's own model without `node`, which would take the whole visible model. Versions 2 and 3 refuse the mode, and their JSON schemas leave out `mesh`, `model` and `node` (`tools/gameschema` strips them from `OccluderDoc`).
- **Geometry**: `scenemodel.meshOccluder` merges the triangle primitives of the named node and its descendants into one `render3d.Occluder` in the object's local space. Each primitive is placed by its node's model-space matrix, built from the nodes' translation, rotation and scale as `Build` places the nodes it makes. Triangles under a mirroring matrix are rewound so single-sided proxies still face out. A node of the object's own model is placed relative to the node the object's node stands for: the `modelNode` it draws, or that node's parent when it is a joint, or the model origin otherwise. Skins and morph targets are ignored. A file or node with no triangles fails the build at `occluder.model` or `occluder.node`.
- **Not drawn**: `gltfObject.nodeWithConsumed` skips the own-model occluder node and its subtree, so it gets no scene3d node, drawable, collider, light or `Built.Models` entry. Its visibility therefore cannot turn the occluder off; only the object's node, or an array copy's node, does, as for a box. `ownOccluderNode` refuses a node that is or contains `modelNode`, and a level of detail of another node (an MSFT_lod alternate, a `_LOD<n>` sibling or a sidecar `lods[].node`), which `Build` would otherwise still draw as that node's level.
- **Copies**: `arrayGeometry` returns each array copy's node when the object has a mesh occluder, and every copy gets an `Occluder` that shares one geometry. An object with no geometry of its own can carry a mesh occluder from a file and draw nothing.
- **Tooling**: `Dependencies`, `tooling/refs` (`FieldOccluderModel`, so `game mv` and `game check` follow the file), `game check` (missing file or node), the editor's move rewrite, merge and conflict resolution, the lightmap digest (an own-model node removed from baked geometry), and the inspector (a "Proxy Mesh" mode with node and file fields) carry the new fields; `Editor.SetObjectOccluder` raises the scene to version 4 for a mesh occluder on a local object and through an override alike.

## Alternatives considered

- **A per-node "occluder-only" flag in glTF extras or the import sidecar**: the issue's second option, and it keeps the proxy a property of the asset across every instance. It was not chosen because a scene author cannot set it without editing the model or its sidecar, an object could not use a proxy from another file, and the scene format already owns the occluder definition and its merge, override and editor paths.
- **Place an own-model node in model space whatever `modelNode` selects**: one rule for every case. It was not chosen because `Build` draws a `modelNode` at the object's node and drops its own transform, so a proxy authored next to the visible node in the same file would land offset from it.
- **Keep the proxy node built but hidden**: animation players and `Built.Node` lookups would still see it. It was not chosen because a hidden node is still something an author or script can show again, which would draw the proxy, and the issue asks for occlusion that does not depend on that node's visibility.

## Consequences

- **Benefits**: an author points a detailed building at a dozen-triangle proxy in the same glTF file or in its own file, the proxy occludes and is never drawn, and the visible mesh adds nothing to the occlusion rasterizer.
- **Costs and known limits**: placement under a `modelMesh` selection or a sidecar-drawn LOD 0 uses the model origin. A proxy node of the object's own model cannot be animated, since `Build` makes no node for it. Overrides that change an occluder's node are checked by `game check` only through the scene that names the object, as for other override model checks.

## Verification

- `go tool nsgo test ./pkg/scenemodel`: `TestMeshOccluderFromOwnModelNodeOccludesWithoutDrawing` (the proxy hides two objects in `render3d.Queue` and `Renderer.Prepare`, draws nothing, and a mirrored quad proxy still occludes), `TestMeshOccluderFromSeparateModel`, `TestMeshOccluderPlacement`, `TestMeshOccluderBuildErrors`.
- `go tool nsgo test ./pkg/sceneformat`: `TestMeshOccluderFieldsAreValidatedAndRoundTrip`, `TestMergeMeshOccluderFields`, `TestMergeCoversAllDocumentFields`, `TestSceneSchemaDescriptionsMatchPublished`.
- `go tool nsgo test ./pkg/editor`: `TestSetObjectMeshOccluder`, `TestSetInheritedObjectMeshOccluderRaisesVersion`, `TestMoveFileUpdatesMeshOccluderModel`; `./pkg/tooling/refs`: `TestSceneOccluderModelRefsScanAndMove`; `./pkg/tooling/assetcheck`: `TestMeshOccluderModelsInScenes`.
- `go run ./tools/gameschema -check`, and `go tool nsgo test ./gameschema` in `tools/`: `TestSceneSchemaV3Shape` and `TestSceneSchemaV4Shape` find the mode and its keys only in the version 4 schema.
