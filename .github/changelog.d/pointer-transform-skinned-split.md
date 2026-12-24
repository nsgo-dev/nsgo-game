### Fixed

- `scenemodel`: a `GLBPointerTarget` translation, rotation or scale track on an envelope-skinned root node splits it as a transform channel does, so the track animates the node keeping the transform instead of the skinned mesh node whose transform glTF ignores (#5062).
