# Agent Note: Report particle collisions when contact begins, not while a particle rests on a collider

Status: implemented

## Problem

A particle that settles on a collider is resolved again on every step: gravity moves it into the collider, and the collider pushes it back to the surface (#4559). In 2D, `RectCollider` reports a hit at `t = 0` for a particle that starts on a face and moves inward, and with `Radius > 0` the overlap branch reports one even at zero velocity. In 3D, `resolvePlane` reports a hit whenever the particle ends on or below the plane. `Emitter.update` appended a `ParticleEventCollision` and fired `TriggerOnCollision` for every hit, and `Emitter3D` fired `SubEmitterAtCollision` outside its `vn < 0` guard, so a pile of settled particles produced a burst of collision children and an `EffectPlayer` collision event (typically an impact sound) on every frame, burned the sub-emitter budget, and made the effect depend on the frame rate.

## Decision

- Collision reporting is edge-triggered on contact. Each particle carries an "in contact" flag that records whether the collider resolved it on its previous step: `Particle.inContact` in 2D, the `Emitter3D.contact` structure-of-arrays slice in 3D. A step with a hit sets it, a step without one clears it, and the collision event and collision sub-emitters fire only on a hit whose flag was clear.
- Position and velocity resolution are unchanged, so resting particles stay on the surface exactly as before.
- Kill paths always report: in 2D `CollideKill` reports even when the flag is set (a resting particle whose emitter switches to kill still dies by collision), and the 3D `Kill` collider path fires `atCollision` and `atEnd` unconditionally.
- Spawning clears the flag (the 2D literal leaves it false, `Emitter3D` spawn writes false), and `swapRemoveAt` carries it with the other per-particle arrays. In 2D a step with collision disabled clears it. In 3D the no-collider fast path does not touch the slice, so `contactTracked` records whether the previous step had colliders and the first collider step after one without clears the live flags before use.
- The contract is documented on `ParticleEventCollision`, `TriggerOnCollision`, `SubEmitterAtCollision` and in `docs/public/{en,zh}/particles.md`.

## Alternatives considered

- **Report only hits with negative normal velocity**: matches what the 3D bounce branch already does for restitution, but a resting particle gains inward velocity from gravity each step, so the guard still holds on every resting step; it also cannot be applied to `CollideStop`, whose resolver does not return a meaningful normal for a `t = 0` hit.
- **Make the colliders stop reporting a hit for a particle starting on the surface**: fixes the symptom at its source, but resolution must keep running to stop resting particles from sinking, and the change would have to be repeated in every 2D and 3D collider, including user-supplied `Collider` and `RaycastCollider3D` implementations the package cannot change.
- **Clear 3D flags in the no-collider fast path**: simpler state, but adds a write per particle to the hottest loop, while the `contactTracked` transition costs one `clear` only when colliders reappear.

## Consequences

- One landing produces one collision event and one collision sub-emitter firing; a bouncing particle reports once per bounce until a rebound no longer leaves the surface for a whole step, then stops.
- A particle that leaves contact for at least one step (lifted by an attractor, or after colliders were removed) reports a new collision when it touches again. A particle that slides from one collider straight onto another without a free step reports only the first contact; revisit this if games need per-collider impact events.

## Verification

`pkg/particles/collide_contact_test.go` covers 2D `CollideStop` and `CollideBounce` with `Bounce: 0`, each with and without `Radius`, a 2D and a 3D `Bounce: 0.5` bounce sequence (no reports on consecutive steps, none after settling), a lifted particle landing again in 2D and 3D, and 3D colliders removed and restored. The resting and bouncing cases fail without the contact flag.
