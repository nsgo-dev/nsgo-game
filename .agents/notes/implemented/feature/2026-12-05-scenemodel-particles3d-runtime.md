# Agent Note: scenemodel CPU particles3d runtime construction

Status: implemented

## Problem

Scene format accepted `particles3d` object records, but `scenemodel.Build` ignored them. Offline callers could validate a particle file yet had no emitter handle to step or seek.

## Decision

`scenemodel` loads each referenced definition through a small `Particles3DResolver` interface. `Assets` implements the interface with the existing versioned YAML loader. `Built.Emitters3D` stores one emitter per object in document order, with the object ID, node, autostart state and CPU `particles.Emitter3D`. `StepParticles` samples each node's world transform before stepping, calls `Step` for running emitters and `Advance` for stopped emitters. `SeekParticles` resets all emitters and replays fixed steps. `StartEmitter` and `StopEmitter` change only the emission state so live particles can age out.

The slice stops before GPU pipeline ownership and transparent render-pass integration. Those APIs can consume the same emitter list without changing scene loading or deterministic simulation.

## Alternatives considered

- Put file loading directly in `scenemodel.Build` by requiring `*Assets`. Rejected because existing custom model resolvers would lose the resolver abstraction used by grid maps and materials.
- Add particle state to `scene3d.Node` attachments only. Rejected because callers need document-order iteration and deterministic seek controls across all emitters.

## Consequences

Build failures identify `particles3d.file` through the existing object field error path. World-space particles keep their previous positions when the owning node moves, while local-space packing follows the updated node transform. Rendering remains absent until a follow-up renderer slice consumes `Built.Emitters3D`.

Tests cover construction, autostart and stop/start control, world-space movement, and byte-level deterministic replay from two independent builds.
