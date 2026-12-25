### Fixed

- `pkg/scenemodel`: `Built.WorldBounds` includes the morph weights of drawables without a skin, instead of measuring only their rest mesh; an instanced drawable's box holds both its built and its morphed shape (#5146).
