### Added

- `gltf/meshopt`: new package exporting the meshopt encoders behind `gltf.CompressGLB` (attribute, triangle and index sequence codecs, and the octahedral, quaternion, exponential and color filters), for tools that compress buffer views with their own layout and filters (#5067).
- `gltf`: `MeshoptOptions.Lossless` makes `CompressGLB` keep every accessor byte for byte, with no filter on float data and no `KHR_mesh_quantization` (#5067).

### Changed

- `gltf`: `CompressGLB` with `KHR` stores normalized-integer `COLOR_n` accessors with the `COLOR` filter and drops their `min` and `max` (#5067).
