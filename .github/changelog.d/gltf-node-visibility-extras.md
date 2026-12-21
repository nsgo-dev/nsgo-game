### Added

- `gltf`, `scenemodel`: `KHR_node_visibility` loads into `gltf.Node.Hidden` and builds hidden scene nodes that can be shown at run time, node extras attach to scene nodes under `scenemodel.ExtrasAttachmentKey`, and `ExportOptions.NodeVisibility` and `NodeExtras` write both back, so hidden parts and node metadata round-trip through `ExportGLB` (#4146).
