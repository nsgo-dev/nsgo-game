# Agent Note: Model cameras in built scenes

Status: implemented

## Problem

Models exported from Blender can contain shot cameras, but scenemodel discarded those camera nodes. Users had to duplicate camera transforms and projection settings in the scene file, and cutscene `useCamera` could not target a model camera.

## Decision

`scenemodel` registers every camera-bearing glTF node that is traversed for a model object in `Built.Cameras`. The generated ID uses `<object>/<node-name>` for a unique non-empty node name and `<object>/#<node-index>` for unnamed or duplicate names. Perspective `yfov` is converted to degrees, orthographic `ymag` to the scene camera's full height, and a zero perspective `zfar` (an infinite far plane) stays at the scene default of 1000 unless `znear` is at or past it, when far becomes 1000 times `znear`. The built `Camera3DDoc` then goes through `sceneformat.CheckObjectCamera3D`, so a glTF camera with values a scene file would refuse (zero or NaN `yfov`, non-positive `znear` on a perspective camera, non-positive `ymag`, far not past near) fails the build with an error naming the model, node and camera instead of producing a degenerate projection. `Camera.ModelNode` identifies the imported node while scene-file cameras leave it empty. Active camera selection prefers current and ordinary scene cameras before model cameras so existing scenes retain their ordering contract. Asset checking resolves model camera targets and validates the referenced node name. Because an object from an instanced scene already has a slash in its ID (`enemy_1/body`) and a glTF node name may contain one, the checker tries every slash in a `useCamera` target, longest object ID first, rather than splitting at the first one. The checker accepts only cameras on the nodes Build walks for the object (the `modelNode` subtree, or the default scene's roots, then the first scene's, then the parentless nodes, and their descendants), so a camera that exists only in another glTF scene is refused at check time as it is missing at runtime.

`ExportGLB` with `ExportOptions.Cameras` writes a model camera with the values of its glTF camera, which `Camera` keeps an unexported pointer to, because `Camera3DDoc` has no aspect ratio, `xmag`, infinite far plane or glTF camera name (#5210). It does so while the camera's `Doc` still gives the projection `modelCameraDoc` derives from that glTF camera; once a caller or an animation pointer changes it, the camera is written from its `Doc` and named after its object, as a scene's camera is. A `Doc.Far` set on a camera that was infinite counts as a change even when it equals the default. Changes glTF cannot store, such as depth of field or a layer mask, do not.

## Alternatives considered

- Find the exported camera's glTF camera through `Built.Models` and the node's index instead of a pointer. `Model.Nodes` holds nil for a node built on the object's own node, so a camera selected with `modelNode` would lose its values.
- Keep model cameras unavailable and require authors to copy Blender camera settings into scene objects. This preserves the old implementation but loses the camera hand-off that model exports already provide.
- Add model cameras only to a separate lookup API. This would require every renderer and cutscene consumer to learn a second camera collection and would break the existing `Built.Cameras` contract.

## Consequences

Model cameras can be rendered directly and targeted by cutscenes, including nested model nodes with their composed scene transforms. `modelMesh` objects still add no cameras because they do not build model nodes. Model cameras are not marked `Current`, and the output viewport aspect ratio remains authoritative. Asset-checking now loads referenced models while indexing cutscene scene metadata.
