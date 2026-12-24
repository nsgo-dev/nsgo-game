### Fixed

- `scenemodel`: a `GLBPointerTarget` `KHR_node_visibility` track no longer splits a glTF-skinned node by itself and is also written on the split skinned mesh root and every LOD node of the target, so hiding a node hides everything it draws (#5114).
