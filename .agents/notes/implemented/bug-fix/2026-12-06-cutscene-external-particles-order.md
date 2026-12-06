# Agent Note: Order external 3D particle emitters by depth

Status: implemented

## Problem

`scenemodel.Renderer.SetParticles3D` accepted external emitters from cutscene control tracks, but submitted them in caller order. Each emitter sorted its own particles, while alpha and premultiplied emitters at different depths were never ordered against one another. A near emitter listed first therefore blended before a far emitter and produced the wrong composite color.

## Decision

`Renderer.prepareParticles3D` records each non-empty external emitter's camera-forward depth and builds a stable far-to-near draw order for alpha and premultiplied blends. Additive emitters remain in caller order because their blend operation is commutative. `drawParticles3D` follows this prepared order while keeping buffer slots stable for upload and lifecycle management.

## Alternatives considered

- **Sort the caller's emitter slice in place**: mutates the timeline's active-emitter list and changes slot identity for GPU buffers, which can cause uploads to target the wrong emitter after `SetParticles3D` updates.
- **Sort only particles inside each emitter**: preserves the existing defect because particles belonging to separate emitters still blend in submission order.

## Consequences

External alpha and premultiplied emitters now match the renderer's far-to-near transparency ordering, with deterministic caller-order ties and unchanged additive behavior. The renderer retains stable buffer slots and allocates one small per-frame ordering slice.

Verification covers two alpha emitters supplied near-first and confirms the far emitter is submitted first. The package test and repository checks run on the corrective branch.
