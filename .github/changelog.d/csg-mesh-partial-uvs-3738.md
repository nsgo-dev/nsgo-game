### Added

- `game/pkg/world3d/csg`: `FromMeshPartialUVs` builds a solid from a mesh whose UVs only some vertices have, keeping theirs and box-projecting the others exactly as `FromMesh` projects a mesh without UVs (#3738).

### Fixed

- `game/pkg/scenemodel`: a `csg.mesh` file where only some triangle primitives have `TEXCOORD_0` keeps those primitives' UVs and box-projects only the others, instead of box-projecting the whole mesh; the CSG cache key records which vertices have UVs for such files, and files with `TEXCOORD_0` on every primitive or on none keep their keys (#3738).
