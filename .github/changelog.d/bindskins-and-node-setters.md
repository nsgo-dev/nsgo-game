### Changed

- `game/scene3d`: `Node.SetLocal`, `SetPosition`, `SetRotation` and `SetScale` leave the subtree's cached transforms alone when the value is unchanged; call `MarkDirty` to force a recomputation (#5162).
- `game/scenemodel`: building a scene with skinned glTF models computes their bind-pose bounds without allocating vertex buffers, and instances of one model share them (#5163).
