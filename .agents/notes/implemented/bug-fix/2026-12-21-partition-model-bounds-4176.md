# Agent Note: Size model objects by their geometry when partitioning a scene

Status: implemented

## Problem

`sceneformat.PartitionScene` decides an object's grid and cell from the world box of its subtree (see [scene-partition-streaming-datalayers](../feature/2026-12-02-scene-partition-streaming-datalayers.md)). On an `xz` partition `localObjectSize3D` knew CSG, box occluders, probes, decals and built-in meshes, but not `model:`, and `game release` and `game partition` called `PartitionScene` without `ObjectBounds`, so every model object (most level content) was a point at its pivot. A 200 m castle went into the 32 m cell of its pivot and was never promoted to a coarser grid, so it streamed in and out as the player crossed that one cell (#4176). External tools that write `grid:` and `alwaysLoaded` themselves still saw the wrong assignment in reports that call `PartitionScene`.

## Decision

- `PartitionOptions.Resolver` (type `any`) loads models the way `BuildPhysics3D` does: through `ModelResolver` when the resolver implements it, else through `FileResolver` with `gltf.LoadModelFS`. `PartitionScene` builds one `physics3DAssetCache` per call, so each model path loads once.
- On an `xz` partition, `localObjectBox3D` returns the object's local box: `ObjectBounds` when it answers, else the model's box when a resolver can load models and the model has vertices, else the existing flat width and depth from `localObjectSize3D`. The model's box is the union of every primitive's `Bounds` (computed from its positions) transformed by its node matrices through `walkGLTFObjectNodes`, so the whole model, a `modelNode` subtree (with that node's own transform replaced by the object's) and a `modelMesh` at the origin are measured as `scenemodel` and the physics colliders place them.
- `objectSubtreeBounds` transforms all 8 corners of the local box through the object's world transform, so an off-center model is placed by the center of its geometry and a tall model counts once `rotX` or `rotZ` lays it down. The other shapes stay flat at Y 0, so their 8 corners are their old 4 and their assignments do not change.
- A model that does not load, or a `modelNode` or `modelMesh` it lacks, fails `PartitionScene` with an error naming the object: a release must not ship a partition built from a guess.
- `game partition` and `game release` pass `sceneformat.FSAssets` over the project directory, the same file system they resolve scenes from. `game check` passes a `ModelResolver` backed by the checker's model cache; a model that does not resolve or load yields an empty document there, since the object's model check already reports it and the partition budgets should still be checked. When a `modelNode` or `modelMesh` cannot be measured, `game check` reruns the partition without the resolver, placing every model object by its pivot, so that mistake is reported once by the model check and does not hide the budget and connection checks.
- An `xy` partition never loads models: its 2D walk does not use 3D transforms, and 3D levels partition on `xz`.

## Alternatives considered

- **Have `gamecli` pass an `ObjectBounds` callback that loads models**: no change to `sceneformat`, but `ObjectBounds` returns only a width and depth centered on the pivot, so an off-center model would still sit in the wrong cell and a tilted one would lose its height; and every other caller of `PartitionScene` (runtime partitioning, `game check`, tools) would have to repeat the loader to get the same answer as a release.
- **Use the glTF accessor `min`/`max` without decoding**: cheaper, but `min`/`max` are optional on non-position accessors, absent for OBJ and STL imports, and the decoded `Primitive.Bounds` already exists and matches what is drawn.
- **Fail `PartitionScene` when a model object has no resolver**: it would surface the old silent behavior to every caller, but would break runtime callers and tests that partition scenes with models and size them through `ObjectBounds` or not at all; a nil resolver keeps the documented pivot placement instead.

## Consequences

- A model larger than its cell goes to the smallest grid whose cells contain it, or to `alwaysLoaded`, in `game partition`, `game release`, `game check` budgets and any direct `PartitionScene` call given the same resolver, and they agree on every assignment.
- Partitioning reads and decodes every model a partitioned `xz` scene names once per call, which costs release time proportional to the models' size.
- A skinned mesh is measured in its bind pose, morph targets and `array:` copies are not counted, and sidecar LOD files are not read; these can still under-size an object.
- Tests: `pkg/sceneformat/partition_model_bounds_test.go` covers pivot placement without a resolver, promotion to a coarser grid and to `alwaysLoaded`, an off-center model, a model laid down by `rotX`, object and parent transforms, `modelNode` and `modelMesh`, `ObjectBounds` precedence, one load per model and none on `xy`, and a missing model's error. `internal/gamecli/partition_test.go` checks that the release path and a direct `PartitionScene` call assign every object of a scene with an OBJ building the same cell, and `pkg/tooling/assetcheck/partition_test.go` checks that `game check` budgets use the model's size and report a broken model or a missing `modelNode` once while still checking budgets.
