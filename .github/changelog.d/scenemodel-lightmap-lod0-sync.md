### Fixed

- `scenemodel`: a lightmap sidecar's UV2 on a part with LODs also updates LOD 0, which `Renderer` draws up close, instead of leaving it with the mesh and MeshID from before the UV2 (#5039).
