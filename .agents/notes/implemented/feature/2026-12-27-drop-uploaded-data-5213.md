# Agent Note: a scene can drop what its renderers have uploaded

Status: implemented

## Problem

After `NewRenderer` a `Built` scene still held all vertex attributes and pictures, the glTF document held the same once more in its buffers, and `Assets`, which `Built` keeps for models added later, cached all of it. In an app that shows a scene all day the Go heap was 946 MB for one scene and 1155 MB for another. Most of that is never read again.

## Decision

`(*Built).DropUploadedData` is an explicit call, because only the caller knows when the last renderer of a scene exists.

- Rigid parts keep positions and indices, which bounds, picking, occlusion and colliders read. `Part.dropped` remembers whether there were tangents and vertex colors, because the choice of the pipeline asks for that in every frame.
- Parts with a skin, morph targets, a lightmap, a cloth, a soft body, LODs or instances keep everything. The renderer reads their vertices after the upload.
- A picture becomes a `render3d.DroppedImage`. It still knows its size and color model, so checks of a material that is set again work, and a conversion to pixels fails with `ErrImageDropped`.
- `Model.Doc` is replaced by a copy without buffers and vertices. The original is not changed, as other scenes may share it.
- `Assets` forgets its models, pictures and simplified meshes, and loads them again when they are needed.

Whatever would need the data returns `ErrDataDropped`.

## Alternatives considered

### Drop the data in `NewRenderer`

Editors, exports, light baking and a second view need it, and all of them come after the first renderer.

### Load the dropped data again when it is needed

`Built` does not know how its parts were changed after `Build`, so what is loaded again could be something else than what is drawn.

## Consequences

- After a lost device the scene must be built again.
- A material that is changed later so that its mesh needs tangents or UVs it was uploaded without is an error.
- Textures of the built scene that another scene shares lose their pictures as well.
