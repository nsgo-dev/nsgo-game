### Added

- `mesh3d`: new package holding the CPU triangle `Mesh`, `VertexAttribute`, `ErrInvalidMesh` and their normal, tangent and subdivision operations; `render3d.Mesh` and `render3d.VertexAttribute` are aliases of them, and `world3d/csg` no longer links the GPU renderer or the audio stack (#4201).

### Changed

- `render3d`: **Breaking** (experimental package): `Mesh.IndexFormat` is replaced by `render3d.MeshIndexFormat(m)`, or by `Mesh.Uses32BitIndices` where only the width matters; `ErrInvalidMesh` and `ErrSubdivideTooLarge` messages now start with `mesh3d:` (#4201).
