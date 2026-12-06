# Agent Note: Drop joint break signals for removed scene objects

Status: implemented

## Problem

`PhysicsScene.handleJointBreakEvents3D` dereferenced `ps.Scene.Objects[objID]` while dispatching a `joint3d.break` signal. A joint-break event can outlive the scene index entry for its joint object when runtime teardown removes that object before the physics event is handled. A missing map entry is a nil pointer, so a valid break could panic the physics step instead of being ignored.

## Decision

The break-event dispatcher checks the scene index entry before reading its lifecycle state. It emits through `Signals` when the physics scene has no built-scene index, or when the indexed joint object is present and live. Missing or freed objects consume the physics break event without dispatching a scene signal. A regression builds a breakable fixed joint, removes its object from `BuiltScene.Objects`, and steps until the joint breaks.

## Alternatives considered

- Remove or delay the physics break event when the object is removed: this would require changing the physics world's event lifetime and could affect callers that consume `JointBreakEvents`; the scene-format boundary can safely discard only the scene signal.
- Keep the direct map dereference and rely on object teardown ordering: this leaves externally mutated or already-pruned scene indexes able to panic during a normal physics step.

## Consequences

A joint break never panics because its scene object is absent from the built-scene index. Live joint objects keep the existing synchronous `joint3d.break` signal behavior. A break that has no live scene object has no scene handler to notify and is intentionally dropped after the physics world removes the joint.
