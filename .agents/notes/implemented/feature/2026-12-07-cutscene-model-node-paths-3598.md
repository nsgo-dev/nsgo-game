# Agent Note: Cutscene model node-path IDs

Status: implemented

## Problem

Cutscene 3D tracks (`ik`, `aim`, `copy`, `parent`, `animation`, `splineik`, `spring`, `stretch`, `driver`, `camera`, `activation`) previously registered only `Built.Objects` by default in `cutscene.TimelinePlayer` and accepted only scene object IDs (plus `useCamera` model cameras) in `assetcheck`. Joints inside a skinned glTF placed with `model:` could not be posed from a scene cutscene without a caller-supplied `Scene3DTarget.Node` lookup, even though `scenemodel` already skins the mesh live from the model's built joint nodes (see [scenemodel skinning](2026-12-05-scenemodel-skinning-3192.md)).

## Decision

Model node-path IDs follow the same `<objectID>/<nodeName>` and `<objectID>/#<nodeIndex>` convention established for [model cameras](2026-12-05-scenemodel-model-cameras.md), resolved across every cutscene track field that takes an object ID:

- **`scenemodel` lookup (`pkg/scenemodel/node_path.go`)**: `Model.Node` / `Model.NodeIndex` resolves either a canonical non-negative `#<index>` into `Model.Nodes` or a unique non-empty trimmed glTF node name among the object's built nodes (refusing ambiguous duplicate names so callers must use `#<index>`). `Built.Node` checks `Built.Objects` first, then tries every `/` split right-to-left (longest object ID first) so instanced scene object IDs (`squad_1/hero/Thigh`) and glTF node names containing `/` both resolve. `Built.NodePath` provides reverse lookup from `*scene3d.Node` to its canonical ID so `spring` tracks automatically discover and register intermediate joints between `root` and `tip`.
- **`cutscene` format and runtime (`pkg/cutscene/`)**: `Parse` accepts `/` and `#` in every object ID field while rejecting malformed paths (leading/trailing `/` or blank segments around `/`). Driver `vars` split `<objectID>.<channel>` from the end so dotted glTF node names such as `hero/Bone.001.rotX` work. `TimelinePlayer` resolves every track and clip target via `Scene3DTarget.Node` first (preserving caller precedence) and then `Built.Node`, covering `ik`, `aim`, `copy`, `parent`, `animation` (both track targets and inner resource track targets), `splineik`, `spring`, `stretch`, `driver`, `camera`, `activation`, `actor`, `control` and custom tracks. `trackObject3D` also records `initDoc3D` when synthesizing a private `ObjectDoc` for a node without a scene document entry so constraint/IK/copy restores reset both `scene3d.Node.Local` and the synthetic doc consistently. `isSelfOrDescendant3D` and `checkParentTrackCycles` compare `*scene3d.Node` identity so aliased paths (`hero/Thigh` vs `hero/#0`) are detected as the same node.
- **`assetcheck` validation (`pkg/tooling/assetcheck/cutscene.go`)**: `loadSceneCutsceneInfo` indexes each model object's built glTF nodes (mirroring `scenemodel.Build`'s `modelNode`, joint-root, active-scene and consumed-LOD rules) with parent index, local scale and camera flags. Every cutscene track check (including `aim`, now checked alongside `ik`, `copy`, `parent`, `splineik`, `spring`, `stretch`, `animation`, `driver`, `camera`, `activation`, `actor` and `control`) resolves targets to a canonical key (`<objectID>/#<index>` for model nodes) so parent-child chains, uniform scale checks and cycle checks work seamlessly across name and index paths. Unknown node paths report the path and up to three nearest existing node names ranked by case-insensitive optimal string alignment distance; duplicate names report the `#<index>` alternatives.

## Alternatives considered

- **Expose glTF joints as entries in `Built.Objects`**: Rejected because `Built.Objects` is the contract for authored scene objects (`sceneformat.Nodes3D`); mixing every internal glTF node into it would bloat `Built.Objects`, risk ID collisions and break callers iterating over scene objects.
- **Use full slash-separated hierarchy paths (`hero/Thigh/Shin/Foot`) instead of `<objectID>/<nodeName>`**: Rejected because `scenemodel` already established `<objectID>/<nodeName>` and `<objectID>/#<nodeIndex>` for [model cameras](2026-12-05-scenemodel-model-cameras.md), and flat node names with `#<index>` disambiguation match glTF's own flat node array while avoiding brittle paths when intermediate rig empties change.
- **Require `Scene3DTarget.Node` callbacks per game**: Rejected because scene-file cutscenes and `game check` need a uniform default convention that works without per-app glue code.

## Consequences

- **Benefits**: Skinned glTF characters placed with `model:` can be posed directly by `ik`, `aim`, `copy`, `parent`, `animation` and all other 3D cutscene tracks in scene files, and `game check` catches typos, duplicate names, broken chains, cycles and non-uniform joint scales before runtime.
- **Costs**: `assetcheck` builds a lightweight `modelNodeIndex` per model object in checked cutscene scenes and keeps its traversal rules (active scene, `modelNode` joint check, consumed sibling LODs) aligned with `scenemodel.Build`. Existing `useCamera` error messages for invalid model-camera node paths now use the richer unknown-node / duplicate-node diagnostic format instead of the generic missing-object message.
