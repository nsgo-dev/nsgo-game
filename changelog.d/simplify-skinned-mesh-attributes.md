### Added

- `pkg/render3d`: `SkinnedMesh` now accepts optional per-vertex `Colors`, `UV2s`, and `Tangents` validated by `SkinnedMesh.Validate` (with `Tangents` and `UV2s` forwarded from glTF primitives by `SkinnedMeshFromGLTF`), and `SimplifySkinnedMesh` preserves and interpolates them (regenerating tangents when UVs are present) alongside skin joints and weights (#3601).
