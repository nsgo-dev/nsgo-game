### Fixed

- `pkg/render3d`, `pkg/scenemodel`: a model with vertex colors drawn with MSAA on a GPU no longer shows single black pixels along grazing edges, where the color was extrapolated below zero (#5370).
