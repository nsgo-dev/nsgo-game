# Agent Note: Removing batched content releases the automatic instancing buffer, and override shaders read the normal matrix only as a direction

Status: implemented

## Problem

Two `pkg/scenemodel` tests failed on `main`.

`TestRendererDynamicAddRemove1000PrefabsZeroLeaksAndZeroSteadyAllocs` found 21504 bytes of GPU buffers still live after every added prefab was removed. Automatic batch instancing (dae10c11f, PR #4746) draws parts that share a mesh and material through one `render3d.InstanceBuffer` of `batchInstDefaultCapacity` (256) instances of `render3d.InstanceStride` (84) bytes, created the first time a multi-instance batch is drawn. Only `Renderer.Close` closed it, so the memory of content that `Remove` had taken away stayed resident.

`TestDrawNormalMatrixFourthColumnIsUnread` flagged the `Renderer.DrawLayout` doc comment that 34b188ac0 (PR #4777) added, which told override shader authors they could read `pbr_draw.normal_matrix`. A toon part keeps its specular in that matrix's fourth column and its face shadow in the w of the other three (`drawToonSpecularOffset`, `drawToonFaceOffsets`), and override draws bind the same per-part draw group, so an override shader reading the matrix any other way than as a direction with w 0 would see toon data.

## Decision

- `Remove` sets `batchInstancingState.removed`. The next `prepareFrame`, before planning, calls `releaseUnbatchableInstances`: when no live `sharedMesh` has more than one reference, which every multi-instance batch needs, it closes the instance buffer and the buffers retired by mid-frame growth. After `BeginFrame` it retires the buffer instead, and the next `BeginFrame` closes it. The next batch creates a new buffer through `uploadBatchInstances`.
- The `DrawLayout` comment now gives the one supported use, `(pbr_draw.normal_matrix * vec4<f32>(normal, 0.0)).xyz`, and says why. The test is unchanged: it scans comments on purpose, so documentation cannot advertise a read the toon packing breaks.

## Alternatives considered

- **Release in `Remove` itself**: `Remove` would scan every mesh slot once per removed handle, and unloading a level removes many handles in one frame; the flag scans once per frame.
- **Release whenever a plan has no multi-instance batch**: the plan is built after `render3d.RenderQueue` snapshots `RenderStats.BufferBytes`, so the frame that drops the batch would still report it, and turning the camera away from batched content would close and recreate the buffer.
- **Take the buffer's bytes into the test's baseline**: that hides the leak the test exists to catch.

## Consequences

- After removing everything that shared meshes, `RenderStats.BufferBytes` returns to its value before that content was added on the next `Prepare` (or after the next `BeginFrame` for callers that use it).
- A `Remove` that leaves a mesh shared by two parts keeps the buffer, even when those parts are culled, so batched scenes do not reallocate it.
- `TestRendererDynamicAddRemove1000PrefabsZeroLeaksAndZeroSteadyAllocs` now also requires the live prefabs to have been drawn as instanced batches, so it keeps exercising the buffer it checks.
