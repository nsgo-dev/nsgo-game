# Agent Note: particles3d cross-emitter transparency ordering

Status: implemented

## Problem

`scenemodel.Renderer` sorted alpha and premultiplied particles inside each emitter, but submitted separate emitters in active-handle order. A near emitter registered before a far emitter could therefore blend first, producing order-dependent colors even when both emitters were visible and otherwise correctly depth-sorted.

## Decision

`prepareParticles` records each prepared emitter's origin depth along the camera forward vector. It stably sorts the prepared particle draws from farthest to nearest before `DrawTransparent`, `RecordScene`, and `CaptureFrame` submit them. Stable ties preserve document order, and per-emitter sorting continues to handle particles within each batch.

## Alternatives considered

- Keep active-handle order. Rejected because document order is unrelated to camera depth and the regression renders the wrong alpha blend.
- Merge all emitters into one instance buffer. Rejected because emitters can use different blend modes, textures, flipbooks, and pipeline layouts, so merging would add a larger batching contract than this corrective fix needs.

## Consequences

Distinct emitter origins now render in the expected far-to-near order for transparent blending. Particles with depth ranges that overlap still rely on each emitter's internal sort and can require a future per-particle batching design for exact global ordering.
