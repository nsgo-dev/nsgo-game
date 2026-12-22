# Agent Note: scene3d Node ergonomics, SkipFrustumCull, and Camera LayerMask / optical Zoom

Status: implemented

## Problem

Everyday scene-graph and camera workflows across `scene3d`, `render3d`, `sceneformat`, and `scenemodel` required manual boilerplate or had functional gaps:

- `scene3d.Node` lacked `Clone(recursive)`, `LookAt(target, up)` under arbitrary parent hierarchies (rotated, non-uniformly scaled, or mirrored), `LocalToWorld`/`WorldToLocal` point and direction helpers, `WalkVisible`, per-node frustum culling opt-out (`SkipFrustumCull`), and a per-camera `OnBeforeRender` hook.
- Neither `scene3d.Scene.CullFrustum*` nor `render3d.DrawItem`/`Queue.Build*` allowed opting a node out of frustum culling for sky domes, vertex-displaced meshes, or procedural geometry with empty or off-frustum bounds.
- `scene3d.Camera`, `sceneformat.Camera3DDoc`, and `scenemodel.Camera` carried no `LayerMask`, `scene3d.Scene` lacked layer-masked frustum/AABB/sphere queries, and `scene3d.Projection` lacked optical `Zoom` and explicit asymmetric orthographic bounds.

## Decision

1. **Parent-inverse direction transform in `Node.LookAt`.** Transforming both world forward `(target - worldPos)` and `up` through `parent.WorldMatrix().Inverse().TransformDir` before calling `math3d.LookRotation` keeps `Node.Local.Rot` accurate under translated, rotated, non-uniformly scaled, and mirrored parents while guarding singular/non-finite matrices and coincident targets without NaN.
2. **O(1)-tracked `skipCull` list in `scene3d.Scene` and safe empty-bounds handling in `render3d.Queue`.** `Scene` tracks `SkipFrustumCull` nodes in a compact swap-removed slice (`skipCull` with 1-based `Node.skipCullSlot`) synced on attach/detach, `SetSkipFrustumCull`, `MarkDirty`, `UpdateTransforms`, and `RebuildBVH`, preserving O(log N) zero-allocation culling for scenes without opt-out nodes and deduplicating nodes that also appear in the BVH. In `render3d.Queue.BuildWithLODViewProj`, empty-bounds `SkipFrustumCull` items bypass frustum and occlusion tests and fall back to the transform's translation column for distance/sort depth so `AABBEmpty().Center()` never introduces NaN.
3. **Zero-value backward-compatible `Camera.LayerMask`, `Projection.Zoom`, and asymmetric orthographic bounds.**
   - `Camera.LayerMask` defaults zero to `LayerAll` via `EffectiveLayerMask()` (and `NewPerspectiveCamera`/`NewOrthographicCamera` initialize it to `LayerAll`). `render3d.CameraView.EffectiveLayerMask()` and `NewCameraView` inherit `Camera.EffectiveLayerMask()` when `CameraView.LayerMask == 0`, and `ViewportRenderer` syncs `ViewportContext.Camera.LayerMask` to `v.EffectiveLayerMask()`. `scenemodel.Renderer.prepareView` resolves an unambiguous `viewMask` from `Renderer.LayerMask()` and `cam.LayerMask` (`0` = match nothing for disjoint masks), propagates it to the queue, fur, 3D particles, billboards, and unlit overlay decals, and restores `r.queue.LayerMask` afterward.
   - `Projection.Zoom` defaults `<= 0` or non-finite values to `1` and scales perspective tangents and orthographic bounds symmetrically around the window center `(cx, cy)` so asymmetric off-center windows zoom in place rather than drifting toward the origin. `Projection.Lerp` preserves zero `Zoom` when both endpoints omit it.
   - Asymmetric orthographic bounds reuse `Projection.Asymmetric` with `OrthoLeft`, `OrthoRight`, `OrthoBottom`, `OrthoTop` (and `orthoLeft`/`orthoRight`/`orthoBottom`/`orthoTop` on `sceneformat.Camera3DDoc`, mutually exclusive with `orthoHeight` and refused on perspective cameras).
4. **Deduplicated post-cull `OnBeforeRender` in `scenemodel.Renderer`.** `Renderer.prepareView` invokes `Node.OnBeforeRender(cam)` top-down at most once per unique surviving node and ancestor (such as glTF object roots) in `r.plan.Opaque`/`r.plan.Transparent`, prunes draws hidden or disabled by callbacks, refreshes `ResolvedDraw.Transform`, `r.plan.Batches`, and `r.items[:r.baseItemCount]` for shadow passes before uniform upload, and clears tracking maps via `defer` so panicking callbacks cannot retain node pointers.
5. **Layer-masked spatial queries match `Scene.Raycast` conventions.** `CullFrustumLayer*`, `QueryAABBLayer*`, and `QuerySphereLayer*` treat a zero mask as matching nothing (callers pass `cam.EffectiveLayerMask()` or `LayerAll`), matching `Raycast`, `RaycastFirst`, `SelectBox`, and `Decal.LayerMask`.

## Alternatives considered

- **Decompose parent world rotation with `parent.WorldTransform().Rot.Inverse().Mul(worldLookRot)` in `Node.LookAt`:** Strongest argument is simplicity and parity with Three.js `Object3D.lookAt`. Rejected because it produces wrong world forward directions whenever an ancestor has non-uniform scale or negative (mirrored) scale.
- **Walk the entire `Scene` tree on every `CullFrustumInto` call to detect direct `Node.SkipFrustumCull` mutations:** Strongest argument is catching direct field writes without `SetSkipFrustumCull` or `UpdateTransforms`. Rejected because an O(N) walk would regress 50k-node BVH culling benchmarks; `Scene` already requires `SetLocalBounds` or `UpdateTransforms`/`RebuildBVH` for direct field mutations on attached nodes.
- **Scale asymmetric orthographic/perspective bounds around the origin `(left/zoom, right/zoom)` instead of the window center:** Strongest argument is slightly simpler arithmetic. Rejected because off-center orthographic windows such as `[10, 20]` shift completely off-target when zoomed instead of zooming into their center.
- **Invoke `OnBeforeRender` for every scene node before frustum culling:** Strongest argument is letting a callback move an off-screen node into the frustum on the same frame. Rejected because it would fire callbacks for off-screen and layer-excluded objects every frame; nodes needing unconditional updates set `SkipFrustumCull = true`.

## Consequences

- **Benefits:** Unified node ergonomics (`Clone`, `LookAt`, local/world conversions, `WalkVisible`, `SkipFrustumCull`, `OnBeforeRender`), end-to-end camera layer mask and optical zoom propagation from YAML through `scenemodel` to `render3d`, and zero-allocation layer-masked spatial queries with full backward compatibility for zero-valued structs.
- **Costs:** Mutating `Node.SkipFrustumCull` directly after `Scene.Add` without calling `SetSkipFrustumCull`, `MarkDirty`, or `UpdateTransforms` will not register the node in `Scene.skipCull` until the next transform update or BVH rebuild. Adding 6 fields to `sceneformat.Camera3DDoc` increases `Camera3DDoc`'s YAML schema and three-way merge surface (`pkg/sceneformat/merge.go`).
