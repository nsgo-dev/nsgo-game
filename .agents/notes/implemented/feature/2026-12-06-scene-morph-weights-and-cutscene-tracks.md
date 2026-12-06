# Agent Note: Per-object scene morphWeights and cutscene morph animation tracks

Status: implemented

## Problem

`scenemodel.Build` previously evaluated glTF morph target weights once on the CPU into a static `render3d.Mesh` using the glTF weights and scene `morphWeights` (see [Scene object morph target weights](2026-12-05-morph-weights-3194.md)). `scenemodel.Drawable` exposed no runtime weight mutation API, target name resolution only checked `mesh.extras.targetNames` (missing Khronos `AnimatedMorphCube.gltf`'s accessor-named targets), and `cutscene.TimelinePlayer` treated `morph.<target>` animation properties as component fields on a component named `morph` instead of driving 3D morph weights. As a result, scenes could not mutate morph targets at runtime and cutscenes could not keyframe morph targets over time, even though `render3d.GPUMorphMesh` already supported runtime morph blending across every GPU backend (see [glTF 2.0 morph target evaluation and GPU morph meshes](2026-11-24-gltf-morph-targets.md)).

## Decision

Runtime morph target posing and cutscene animation are wired end-to-end across four packages on top of the version 4 `sceneformat.ObjectDoc.MorphWeights` contract while keeping static meshes without morph targets on the existing shared static geometry path:

- **`pkg/gltf`**: `Mesh` gains `Mesh.MorphTargetNames() []string` alongside the existing `Mesh.TargetNames() []string`. Target names resolve from `Mesh.Extras` (`targetNames`), falling back to `Primitive.Extras` (`targetNames`) and target accessor names (populated during `loadMeshes` for assets such as Khronos `AnimatedMorphCube.gltf`'s `"thin"` and `"angle"` when extras omits them).
- **`pkg/scenemodel`**: Primitives with morph targets keep their `render3d.MorphMesh` (`Base`, `Targets`, initial `Weights`) on `Part` (unrolling target position deltas and `COLOR_0` alongside `flatShaded` when a primitive has no normals), allocate a unique `MeshID`, and upload per-instance as `*render3d.GPUMorphMesh` in `Renderer` instead of sharing a static `GPUMesh` via `meshByKey` (while also updating auxiliary `GPUColoredMesh`, normal-map tangent, and smoothed outline buffers when present, and applying morph deltas before skeletal skinning on skinned+morphed parts). Static primitives without morph targets stay untouched on the cached shared static `GPUMesh` path. `Drawable` exposes `MorphTargetNames() []string` (falling back to decimal indices `"0"`, `"1"`, … for unnamed targets), `MorphWeights() []float32`, `MorphTargetIndex(name string) int`, and `SetMorphWeights(weights []float32) error`. A generation counter (`morphGen`) on `Drawable` lets `Renderer.Prepare` / `PrepareScene` lazily push changed weights to `GPUMorphMesh.SetWeights` and `Update(dev)` before shadow and main passes while using `GPUMorphMesh.Bounds()` for culling and directional shadow bounds. `Build` applies `ObjectDoc.MorphWeights` to every mesh under the object carrying a matching target (exact name first, then canonical decimal index fallback) and reports any unmatched key as a `*sceneformat.FieldError` at `morphWeights.<key>`.
- **`pkg/animclip` and `pkg/cutscene`**: The `morph.` prefix is reserved (`animclip.PropertyMorphPrefix`) and never falls through to component fields. `cutscene.TimelinePlayer` binds `morph.<targetName>` (and `morph.<index>`) tracks in `NewTimelinePlayer`, returning a `*TimelineFieldError` at `tracks[i].clips[j].animation` when the target collides with a component named `morph`, names no target on the object's model, uses non-numeric or non-finite keys, or targets a non-3D scene. During `Seek` and `Update`, clip weights blend (including `blend: add`) over the snapshotted authored weights in a per-drawable working slice and flush once per drawable through `Drawable.SetMorphWeights`; outside clips (when `hold` is false) and on `Reset`, authored weights are restored on both the drawables and `ObjectDoc.MorphWeights`.

## Alternatives considered

### Baking per-object `morphWeights` statically at `Build` time and only using `GPUMorphMesh` for cutscenes

Static CPU baking in `Build` would share GPU buffers when two objects happen to author identical static morph weights. It was rejected because `Drawable.SetMorphWeights` must work on any morphed drawable built by `scenemodel.Build` without rebuilding the scene or recreating GPU buffers, and `GPUMorphMesh` already skips both CPU blending and `WriteBuffer` whenever weights do not change, so static morphed instances pay zero per-frame cost.

### Allowing `morph.<field>` to fall back to a component named `morph` when the object has no model

Falling through to component fields would keep a hypothetical `"morph"` component animatable on non-model objects, at the cost of making typos or missing-model mistakes on 3D scenes silently mutate or no-op instead of failing at load. Reserving the `morph.` prefix and explicitly failing on any collision with a component named `morph` matches the issue contract and prevents silent no-ops.

### Reading only `Mesh.Extras.targetNames` without accessor-name fallback

Strictly reading only `Mesh.Extras.targetNames` fails on the unmodified Khronos `AnimatedMorphCube.gltf` sample checked into `pkg/gltf/testdata/khronos/AnimatedMorphCube/`, which was exported by Unity's glTF Tools with `"thin"` and `"angle"` on the target accessors' `name` fields rather than `mesh.extras.targetNames`. Falling back to target accessor names only when `extras.targetNames` omits a slot keeps standard `extras.targetNames` authoritative while making real-world Unity exports work out of the box.

## Consequences

- **Benefits**:
  - Authors and headless tools can pose morphed glTF models per object in YAML (`morphWeights`) and animate them smoothly over time in 3D timeline cutscenes (`morph.<target>`), with exact restoration after clips end and full compatibility on both full and `nsgotest.NoGPUCompute` GPU profiles.
  - Static meshes without morph targets retain identical rendering and shared GPU mesh caching.
  - Load-time validation reports exact YAML field paths for unknown targets, missing `model`, non-finite weights, and `morph` component collisions.
- **Costs & limits**:
  - Every morphed primitive allocates its own `GPUMorphMesh` vertex buffer in `Renderer` rather than sharing one static buffer across instances, proportional to the number of morphed instances in the scene.
  - `Drawable.SetMorphWeights` updates GPU buffers and renderer culling bounds on `Renderer.Prepare` / `PrepareScene`; `Part.Mesh` keeps the initial built pose for static inspection and `AttachMeshColliders`.

## Verification

- `pkg/gltf/morph_test.go` verifies `Mesh.MorphTargetNames()` across `AnimatedMorphCube.gltf` accessor names, `MorphPrimitivesTest.gltf` unnamed targets, `Mesh.Extras.targetNames` precedence, and `Primitive.Extras.targetNames` fallback.
- `pkg/sceneformat/morph_weights_test.go` verifies YAML round-trip determinism, negative-zero normalization, version gating, field-path errors, overrides, three-way merge, and `LightmapSceneHash`.
- `pkg/scenemodel/morph_test.go` verifies `morphWeights`, multi-mesh objects, static mesh sharing, `Drawable` API errors, golden software-GPU renders of `AnimatedMorphCube` at two poses, and pixel parity across full and `nsgotest.NoGPUCompute` profiles.
- `pkg/animclip/morph_test.go` and `pkg/cutscene/timeline3d_morph_test.go` verify `morph.<target>` lookup/collision, `Seek`/`Update`/post-clip restoration, multi-mesh ease blending, load-time `TimelineFieldError` refusals, golden renders at `t=0` and clip end plus post-clip visual restoration, and full vs `nsgotest.NoGPUCompute` parity.
