---
Status: proposed
Date: 2026-12-06
Issue: 3263
---

# Physics on the scenemodel render path

## Decision

Expose physics simulation from `scenemodel.Built` so renderers can step body3d/collider3d scenes without constructing a parallel `sceneformat.BuiltScene`. Simulation writes world poses back to each 3D node and its document object. Include static CSG and terrain colliders discovered during the build. Provide fixed-step `SeekTo` replay, restoring snapshots when seeking backward, and invoke `BeforeStep` before every fixed step so animated kinematic bodies remain deterministic.

## Rejected alternatives

- Requiring callers to build a second `sceneformat.BuiltScene` couples the render path to the 2D runtime and leaves node transforms unsynchronised.
- Advancing only from the displayed frame makes out-of-order rendering and timeline seeking order-dependent.

## Verification

The implementation must cover component shapes, parent-local pose conversion, CSG/terrain colliders, and deterministic forward/reverse/random seek tests while preserving `sceneformat.BuildPhysics` behavior.
