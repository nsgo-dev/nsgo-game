### Fixed

- `gltf`, `anim3d`, `scenemodel`: `KHR_node_visibility` `visible` pointer tracks play back: `Document.SetPointer` sets `Node.Hidden`, `Model.ApplyPointers` shows or hides the built node, sampling steps between keys, and `anim3d` rests at the node's loaded visibility instead of hiding it (#5123).
