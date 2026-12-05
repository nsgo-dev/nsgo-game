# Agent Note: scenemodel CPU particles3d runtime construction

Status: implemented

## Problem

Scene format accepted `particles3d` object records, but `scenemodel.Build` ignored them. Offline callers could validate a particle file yet had no emitter handle to step or seek.

## Decision

`scenemodel` loads each referenced definition through a small `Particles3DResolver` interface. `Assets` implements the interface with the existing versioned YAML loader. `Built.Emitters3D` stores one emitter per object in document order, with the object ID, node, autostart state and CPU `particles.Emitter3D`. `StepParticles` samples each node's world transform before stepping, calls `Step` for running emitters and `Advance` for stopped emitters. `SeekParticles` resets all emitters, restores each run state to `autostart`, and replays fixed steps, so a seek does not depend on earlier `StartEmitter` or `StopEmitter` calls. The file's `seed` passes through unchanged, so a scene emitter simulates exactly like `particles.NewEmitter3D` on the same file, including seed 0. `StartEmitter` and `StopEmitter` change only the emission state so live particles can age out.

The slice stops before GPU pipeline ownership and transparent render-pass integration. Those APIs can consume the same emitter list without changing scene loading or deterministic simulation.

## Alternatives considered

- Put file loading directly in `scenemodel.Build` by requiring `*Assets`. Rejected because existing custom model resolvers would lose the resolver abstraction used by grid maps and materials.
- Add particle state to `scene3d.Node` attachments only. Rejected because callers need document-order iteration and deterministic seek controls across all emitters.

## Consequences

Build failures identify `particles3d.file` through the existing object field error path. The node's world rotation composes with the file's `rotation` (zero meaning identity) into `Emitter3D.Rotation`, while `direction` and `up` stay in the file's frame. `Emitter3D` applies `Rotation` to spawn offsets and velocities in world space and to live particles in local space, so rotating `direction` as well would apply the node rotation twice. World-space particles keep their previous positions when the owning node moves, while local-space packing follows the updated node transform. The editor's `scene3DAssets` resolver implements `Particles3DResolver`, so the editor's 3D view and probe baking keep building scenes with `particles3d` objects. Rendering remains absent until a follow-up renderer slice consumes `Built.Emitters3D`.

Tests cover construction, autostart and stop/start control, world-space particles across a node move, node rotation in world and local space with and without a file `rotation`, the zero seed, seeking from autostart, the editor resolver, and deterministic replay from two independent builds.
