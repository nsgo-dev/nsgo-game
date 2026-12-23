# Agent Note: 3D particle visibility bounds, fire-and-forget spawns, and 2D/3D bone/socket attachment

Status: implemented

## Problem

3D particle emitters in `pkg/particles` and `pkg/scenemodel` had no visibility bounds and were never frustum-culled in `Renderer.prepareParticles` or `SetParticles3D`, paying depth-sort, GPU upload, and draw costs even when behind the camera. Games also lacked a fire-and-forget spawn API for transient 3D effects (requiring manual `SceneDoc`/`Build`/`Add`/`Remove` lifecycles or hand-rolled pools) and could not declaratively attach 2D or 3D particle emitters to skeletal bones or sockets with selective position/rotation/scale follow rules.

Related notes: [scenemodel-particles3d-runtime](2026-12-05-scenemodel-particles3d-runtime.md), [particles-effect-lifecycle-4568](2026-12-23-particles-effect-lifecycle-4568.md).

## Decision

1. **Single-pass dynamic bounds and fixed bounds (`pkg/particles`)**:
   - `Emitter3D` maintains conservative particle bounds (`dynBounds`) and trail bounds (`trailBounds`) during `stepFastRange`, `stepGeneralRange`, `stepWithBudget`, and `emitBatchWithParams` with no second pass over live particles. Parallel worker paths accumulate per-worker AABBs on a stack buffer and union them after `wg.Wait()`.
   - For `SpaceLocal` without per-particle anchors, `dynBounds` stays in emitter-local space and is transformed by `(Position, Rotation)` in `Emitter3D.Bounds()`, so moving or rotating the emitter between `Step` and `Bounds` remains exact.
   - `Emitter3DConfig.Bounds` (`bounds: {center, size}` in `.particles3d.yaml`) maps to `Emitter3D.FixedBounds *Bounds3D`; when non-nil, `Emitter3D.Bounds()` transforms that emitter-local box by `(Position, Rotation, Scale)` instead of dynamic bounds, even when no particles are live yet.
   - `Emitter3D.Scale` (3D `math3d.Vec3`, zero defaults to `(1, 1, 1)`) and `Emitter.Scale` (2D `float32`, zero defaults to `1`) scale emission shape offsets and spawned particle sizes when `follow.scale` is enabled.

2. **Frustum culling and `offscreen: pause` (`pkg/sceneformat`, `pkg/scenemodel`)**:
   - `Particles3DRef` adds `cullMargin` (`>= 0`) and `offscreen` (`simulate | pause`, default `simulate`).
   - `Renderer.prepareParticles` and `prepareExternalParticles` test each emitter's bounds (expanded by `CullMargin`) against `cam.Frustum().IntersectsAABB`, skipping depth sort, GPU upload, draw, and frame stats when outside (unless `Node.SkipFrustumCull` is set).
   - For `offscreen: pause`, `prepareParticles` (and `Built.UpdateParticlesVisibility`) records `em.offscreen`; `StepParticles` skips stepping off-screen paused emitters so particle count and PRNG state remain untouched.

3. **Pooled fire-and-forget 3D spawns (`pkg/scenemodel`)**:
   - `Renderer.SpawnParticles3D` and `Renderer.SpawnParticles3DAttached` resolve `.particles3d.yaml` definitions and quad draw-pass material textures once per `ref` through `r.built.models`, pool `{emitter, gpu}` instances per definition, step them via `Renderer.StepParticles` (and `Built.StepParticles` via `onStepParticles` hook), and recycle each spawn back to its pool once `!emitter.IsEmitting() && !emitter.Active()` (or immediately on `StopAndClear`).
   - `ParticleHandle` uses `(slot, generation)` handles so recycled slots never alias stale handles.

4. **2D and 3D bone/socket attachment (`pkg/sceneformat`, `pkg/scenemodel`)**:
   - `ParticlesFollowDoc` uses `*bool` pointers for `position`, `rotation`, and `scale` (defaults `true`, `true`, `false`) for lossless YAML round-trips; `scenemodel.FollowRule` uses plain `bool` fields for ergonomic Go literals in `SpawnParticles3DAttached`.
   - 3D `Particles3DRef.Attach` resolves `<objectID>`, `<objectID>/<gltfNode>`, `<objectID>/#<index>`, glTF sockets (`Built.Socket`), and `scene3d.Node` sockets (`<path>@<socket>` or `<path>/<socket>`) in a post-pass after all objects, models, and sockets are built (`BuildWith` and `BuildObject`), returning `*sceneformat.FieldError` on unknown targets.
   - 2D `ParticlesRef.Attach` (`{object, bone}`) binds in a post-pass in `sceneformat.Build` to the target object's `Skeleton.WorldBone`, and `BuiltScene.UpdateWithViews` updates skeletons before syncing attached emitters so attached particles follow animated bones without one-frame lag.

## Alternatives considered

- **Recomputing `Emitter3D.Bounds()` on demand with a second pass**: rejected because `prepareParticles` runs every frame and a second pass over 10k+ particles adds unnecessary memory bandwidth when `Step` already visits every particle.
- **Naming the fixed bounds field `Bounds` on `Emitter3D`**: rejected because Go forbids a struct field and a method (`Bounds() (math3d.AABB, bool)`) sharing the same name; `Emitter3DConfig.Bounds` keeps the concise YAML/config name while `Emitter3D.FixedBounds` avoids the collision.
- **Creating temporary `Built` handles per `SpawnParticles3D` call**: rejected because `Build`/`Add`/`Remove` allocates per-spawn scene trees and GPU textures/buffers instead of pooling per definition.

## Consequences

- **Benefits**: Off-screen 3D emitters incur zero sort, upload, or draw cost; ambient emitters with `offscreen: pause` incur zero CPU simulation cost; high-frequency transient 3D effects stay bounded in memory and GPU buffers by peak concurrency; 2D and 3D bone/socket attachments work declaratively in YAML with strict field-path validation.
- **Costs**: `Emitter3D.stepFastRange` and `stepGeneralRange` perform per-particle AABB min/max updates in the hot loop (register-only float min/max with zero heap allocations). `BuiltScene.UpdateWithViews` now steps skeletons in an earlier pass before emitters, which keeps bone-attached emitters in sync within the same frame.
