# Agent Note: OpenVDB active voxel iteration and undecoded grids

Status: implemented

## Problem

Reading a sparse `OpenVDBGrid` meant densifying its bounding box, whose cost follows the box and not the data. A file with one grid of a tree type the reader does not decode could not be loaded at all (#5069).

## Decision

1. **`ActiveVoxels` and `ActiveTiles` are separate iterators.** A tile covers up to 4096 voxels a side with one value; expanding it inside `ActiveVoxels` would bring back the cost the iterator avoids.
2. **Both yield `[3]float32`**, a scalar in component 0, so one signature serves scalar and vector grids.
3. **A grid whose tree is not decoded stays listed** with its name, metadata and transform and an empty `ValueType`. Its end offset in the file lets the reader step over it. Densifying it is an error, and the fog volume's choice of a scalar grid passes over it.
4. Integer vector trees are still not decoded: no consumer needs them.

## Alternatives considered

- **One iterator that expands tiles into voxels**: simpler to call, but one 4096-voxel tile would yield billions of values.
- **Skipping undecoded grids without listing them**: the caller could not tell a missing grid from an unsupported one.

## Consequences

- **Benefits**: files that mix density with point data load, and tools can walk large sparse grids.
- **Costs**: a caller must handle tiles as well as voxels to see every active value.
- **Verification**: `pkg/render3d/openvdb_test.go` and `pkg/scenemodel/fog_volume_grid_internal_test.go`.
