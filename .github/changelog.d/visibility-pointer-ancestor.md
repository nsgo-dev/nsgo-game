### Fixed

- `scenemodel`: a `GLBPointerTarget` `KHR_node_visibility` track on an ancestor is also written on the skinned mesh roots and LOD roots its descendants draw outside its subtree, combined into one STEP track where a node has its own visibility track, so hiding a character through its root hides its mesh (#5125).
