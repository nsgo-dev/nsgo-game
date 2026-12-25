### Fixed

- `pkg/scenemodel`: `Renderer` draws an instanced drawable at its morph weights, which all of its instances share, and its mesh collider and bounds follow them (#5150).
- `pkg/scenemodel`: `Built.GeometryChanged` sets the node bounds of a morphed drawable to its shape at the current weights instead of the rest shape (#5150).
