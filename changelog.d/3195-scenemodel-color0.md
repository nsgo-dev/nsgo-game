### Added

- `pkg/scenemodel`: `Build` keeps a glTF primitive's `COLOR_0` on `Part.VertexColors`, one linear RGBA value per vertex of `Part.Mesh`, so a game's own renderer can draw vertex colors without parsing the model again; `Renderer` does not draw them yet (#3195).
