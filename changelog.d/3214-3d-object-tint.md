### Added

- `pkg/scenemodel`: an object's `tint`, `modulate` and `selfModulate` now recolor the RGB base color of the 3D parts it draws (primitives, glTF model nodes, grid map tiles and CSG results), composed as for 2D sprites and read from the documents every frame, so direct writes and `animclip` `tint` tracks show without a rebuild; objects sharing a material file still share one GPU material (#3214).
