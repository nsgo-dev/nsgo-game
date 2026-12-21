### Added

- `game/gltf`: add pure-Go PLY mesh and point-cloud loader (`LoadPLY`, `LoadPLYBytes`, `LoadPLYFS`, and `.ply` support in `LoadModelFS`) decoding ASCII, binary little-endian, and binary big-endian files with fan-triangulated polygons, normalized vertex colors, UVs, normals, and custom scalar attributes (#4299).
- `game/gltf`: add pure-Go `ExportOBJ` (with accompanying `.mtl`), `ExportSTL` (binary and ASCII), and `ExportPLY` (ASCII and binary little/big-endian meshes and point clouds) exporters with baked node world transforms (#4299).

### Changed

- `game/gltf`: upgrade OBJ/MTL import in `LoadModelFS` with `map_Ke`, `map_d` opacity packing, `-s`/`-o` texture UV transforms (`KHR_texture_transform`), `Ns`/`Ks` roughness fallback, `.webp` maps (`EXT_texture_webp`), and area-weighted smoothing-group normals when `vn` is absent (#4299).
