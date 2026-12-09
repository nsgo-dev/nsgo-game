# Agent Note: Keep the four strongest skin influences across every JOINTS_n/WEIGHTS_n set

Status: implemented

## Problem

`pkg/gltf` decoded only `JOINTS_0` and `WEIGHTS_0`, and `scenemodel.primitiveSkin` and `render3d.SkinnedMeshFromGLTF` renormalized those four weights. A vertex whose largest weight lived in `WEIGHTS_1` lost that joint and was pulled toward the set-0 joints at full strength, with no error or warning (nsgo-dev/nsgo-game#3676). glTF 2.0 lets a client support only four influences, but not by ignoring which four are strongest.

## Decision

- `gltf.Primitive.JointSets` / `WeightSets` hold every `JOINTS_n` / `WEIGHTS_n` set; index 0 is the same slice as `Joints0` / `Weights0`, which stay for compatibility. Sets past 0 are decoded and charged like set 0, must come in pairs with one entry per vertex, end at the first `n` with neither attribute, are capped at 16, and go through the same finite-weight and joint-range validation (`validateSkinnedJoints` checks every set).
- `Primitive.Influences(v)` is the one selection rule: with one set, or when the extra sets carry no weight for `v`, it returns set 0 unchanged, so single-set models build byte-identically. Otherwise it sums the weights of a joint named more than once, sorts stably by weight (ties keep the lower set and slot), keeps four, and returns the dropped share of the vertex's total weight. Weights are returned as authored; callers normalize.
- `scenemodel.primitiveSkin`, `render3d.SkinnedMeshFromGLTF` and the editor's CPU-skinned import preview all call `Influences`.
- `scenemodel.Model.InfluenceLoss` (a `gltf.InfluenceLoss`: vertices with dropped weight and the largest dropped share) sums `Primitive.InfluenceLoss` over the meshes of the model's built skinned nodes, so tools can report it without re-reading the file.

## Alternatives considered

1. **Eight-influence skinning in `render3d`**: no weight lost. Rejected for this change because it needs a second vertex layout, shader variants and palette path on every backend; the issue lists it as optional, and the selection keeps working as the fallback when it lands.
2. **Fail Build when a vertex has more than four influences**: loud. Rejected because glTF allows a four-influence client, and exporters routinely write a near-zero `WEIGHTS_1`; the report keeps such files loading.
3. **Replace `Joints0` / `Weights0` with the slices of sets**: one representation. Rejected because every consumer of the package reads the two fields; keeping them as aliases of set 0 changes no caller.

## Consequences

- **Benefits**: models exported with "include all bone influences" deform with their dominant joints, and the loss is visible on `Model`.
- **Costs**: vertices with more than four influences still deform differently from the authoring tool; the dropped share says by how much. `Influences` allocates for vertices with extra weight, which only costs at load.
