### Added

- `render3d`: `Mesh.GenerateMikkTSpaceTangents` builds MikkTSpace tangents in pure Go (#4047).

### Fixed

- `scenemodel`: normal-mapped parts without glTF tangents get MikkTSpace tangents and shade without seams (#4047).
- `scenemodel`: generated `ratio` LOD levels of normal-mapped parts get MikkTSpace tangents too (#4047).
