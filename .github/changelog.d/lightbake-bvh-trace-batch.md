### Added

- `pkg/render3d/lightbake`: export `NewBVH` over plain triangle meshes and `(*BVH).TraceBatch` for batched closest-hit and any-hit CPU/GPU ray queries sharing the hardware BVH traversal shader (#4453).
