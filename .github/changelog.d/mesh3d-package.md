### Added

- `mesh3d`: new package holding the CPU triangle `Mesh`, `VertexAttribute`, `ErrInvalidMesh` and their normal, tangent and subdivision operations; `render3d.Mesh` and `render3d.VertexAttribute` are aliases of them, and `world3d/csg` no longer links the GPU renderer or the audio stack (#4201).

### Changed

- `render3d`: **Breaking** (experimental package): `Mesh.IndexFormat` is replaced by `render3d.MeshIndexFormat(m)`, or by `Mesh.Uses32BitIndices` where only the width matters; `ErrInvalidMesh` and `ErrSubdivideTooLarge` messages now start with `mesh3d:` (#4201).
- `render3d`, `render3d/lightbake`, `scenemodel`, `voxel` and `world3d/csg`: signatures that named `render3d.Mesh`, `render3d.VertexAttribute` or `render3d.VertexAttributeFormat` now name the `mesh3d` types they alias, so source code compiles unchanged, though reflection reports the new package (`%T` prints `mesh3d.Mesh`) (#4201).
