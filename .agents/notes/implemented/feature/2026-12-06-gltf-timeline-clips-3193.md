# Agent Note: Seekable glTF animation clips in cutscenes

Status: implemented

## Problem

Timeline animation tracks only loaded authored `resource.Animation` files. Scene models already carried glTF animation channels, but no cutscene field could select them and `Seek` could not pose their node hierarchy.

## Decision

`scenemodel.Built.Models` exposes each model document and a node-indexed mapping of the scene nodes created from it. Animation clips use `gltfClip` to select a named document animation, with `clipOffset`, `speed` and `loop` controlling deterministic local sampling. The timeline creates an `anim3d.Player`, seeks it from the timeline timestamp, and blends the sampled local transforms over each node's rest transform. The implementation is intentionally limited to rigid node transforms. Skin palette upload remains with the separate skinning work.

## Alternatives considered

Keeping glTF clips behind a game-owned state machine would preserve the existing actor API, but it cannot make `Seek` deterministic without exposing the model document and node mapping. Converting every glTF clip to authored resource files would duplicate source data and lose the source clip's interpolation.

## Consequences

Existing resource animation clips continue to use their current loader. A missing built model, unknown clip name or invalid target is reported at the `gltfClip` field. `Built.Models` keeps nil entries for nodes omitted by model selection or LOD consumption, allowing future skinning support to share the same mapping.
