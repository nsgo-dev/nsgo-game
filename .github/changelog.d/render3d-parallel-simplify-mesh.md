### Changed

- `pkg/render3d`: `SimplifyMesh` and `SimplifySkinnedMesh` parallelize dense-mesh decimation across available CPU cores via deterministic spatial clustering and a global seam pass with bit-identical output regardless of `GOMAXPROCS` (#4861).
