### Changed

- `pkg/render3d/lightbake`: `UnwrapMesh` now accelerates per-chart UV overlap checks with an adaptive UV-space spatial hash, reducing chart growth from quadratic to near-linear time on large smooth meshes while producing bit-identical UVs (#3616).
