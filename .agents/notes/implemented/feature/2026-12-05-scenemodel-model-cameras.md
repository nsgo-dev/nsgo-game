# Agent Note: Model cameras in built scenes

Status: implemented

## Problem

Models exported from Blender can contain shot cameras, but scenemodel discarded those camera nodes. Users had to duplicate camera transforms and projection settings in the scene file, and cutscene `useCamera` could not target a model camera.

## Decision

`scenemodel` registers every camera-bearing glTF node that is traversed for a model object in `Built.Cameras`. The generated ID uses `<object>/<node-name>` for a unique non-empty node name and `<object>/#<node-index>` for unnamed or duplicate names. Perspective `yfov` is converted to degrees, orthographic `ymag` to the scene camera's full height, and a zero perspective `zfar` stays at the scene default. `Camera.ModelNode` identifies the imported node while scene-file cameras leave it empty. Active camera selection prefers current and ordinary scene cameras before model cameras so existing scenes retain their ordering contract. Asset checking resolves model camera targets and validates the referenced node name.

## Alternatives considered

- Keep model cameras unavailable and require authors to copy Blender camera settings into scene objects. This preserves the old implementation but loses the camera hand-off that model exports already provide.
- Add model cameras only to a separate lookup API. This would require every renderer and cutscene consumer to learn a second camera collection and would break the existing `Built.Cameras` contract.

## Consequences

Model cameras can be rendered directly and targeted by cutscenes, including nested model nodes with their composed scene transforms. `modelMesh` objects still add no cameras because they do not build model nodes. Model cameras are not marked `Current`, and the output viewport aspect ratio remains authoritative. Asset-checking now loads referenced models while indexing cutscene scene metadata.
