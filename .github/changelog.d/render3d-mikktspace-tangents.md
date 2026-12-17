### Added

- `game/pkg/render3d`: `Mesh.GenerateMikkTSpaceTangents` builds MikkTSpace tangents with glTF's handedness, a pure-Go port of the reference `mikktspace.c` (#4047).

### Fixed

- `game/pkg/scenemodel`: normal-mapped parts without a glTF `TANGENT`, the built-in primitives included, get MikkTSpace tangents, so normal maps baked in Blender, Substance and other tools shade without seams, and the sphere's poles no longer flip handedness (#4047).
- `game/pkg/scenemodel`: generated `ratio` LOD levels of normal-mapped parts get MikkTSpace tangents too, so the normal map no longer flips when a level switches in (#4047).
