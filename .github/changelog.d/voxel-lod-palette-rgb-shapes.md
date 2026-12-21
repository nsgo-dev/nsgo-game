### Added

- `pkg/voxel`: palette and bit-packed chunk block storage (`0`/`1`/`2`/`4`/`8`/`16`-bit dynamic growth and compaction), multi-LOD (`2x`/`4x`/`8x`) distant chunk meshing with boundary skirts, colored 12-bit RGB block lighting (`BlockDef.EmissiveRGB`, `World.BlockLightRGB`, `CombineLightColorRGB`), and non-cube block shapes (`ShapeSlab`, `ShapeStair`, `ShapeCross`, `ShapeFluid`, `ShapeCustom`) with per-voxel `BlockState` metadata and YAML `stateRuns` persistence (#4395).
