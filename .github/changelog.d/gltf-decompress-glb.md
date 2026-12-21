### Added

- `gltf`: `DecompressGLB` decodes every meshopt bufferView of a `.glb` into plain BIN chunk data and drops the extension, its fallback buffer and the compressed streams, the inverse of `CompressGLB` (#4133).
