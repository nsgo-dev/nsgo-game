# Play glTF clips from cutscene animation tracks

## Decision

Expose each model's glTF document and emitted node mapping on `scenemodel.Built.Models`. Animation clips may select an embedded clip with `gltfClip`, with optional loop, speed, and clipOffset. Cutscene evaluation uses `anim3d.Player.Seek` and blends sampled local transforms onto the model nodes.

## Rejected alternatives

Re-keying glTF channels into resource.Animation files would duplicate authored data and lose deterministic source clip timing. Advancing a player with Update would make Seek dependent on prior playback history.
