# Agent Note: physics3d contact events report the solver impulse

Status: implemented

## Problem

`physics3d.ContactEvent` carried the bodies, child indices, point, normal and depth of a contact but not how hard the bodies hit. The sequential-impulse solver accumulates a normal and a friction impulse per manifold point, yet nothing kept them after the substep, so games and tools such as `kiln rigidbody -contact-events` estimated impact strength from velocity or momentum changes that every contact of a body shares (#4108).

## Decision

`ContactEvent` gains `NormalImpulse float32` and `TangentImpulse Vec3`, both in N*s and summed over the whole `World.Step`:

- `accumulateContactImpulses` runs after the velocity solver (sequential or parallel islands) and shock propagation in every substep. It sums the accumulated `solverContact.normalImpulse` and `tangentImpulse` of each body-body manifold span in span order and adds them to the pair's `activeContactRecord`, which `reconcileContactEvents` turns into `ContactEnter` and `ContactStay` events.
- Within a substepped `Step`, `recordContact` (or `runPreSolve` when `World.PreSolve` is set) carries the record's earlier impulses forward when it refreshes the pair's geometry, so the event holds the sum over all substeps.
- `resolveImpact3D` returns the normal impulse a continuous-collision impact applied, and `sweepFastBody` adds it to the body-body record, creating the record as before when the discrete narrowphase missed the pair.
- The event is in canonical order: `BodyA` received `Normal*NormalImpulse + TangentImpulse` and `BodyB` the negation. The tangent impulse is negated when the solver's body order is the reverse of the event order.
- Impulses are zero on `ContactExit`, trigger events, and pairs the solver skipped. The resting-pair preservation path zeroes them, and `trySkipSleepingStep` clears them on the replayed `ContactStay` events and their active pairs through `clearSkippedStepImpulses`.
- `ActiveContacts` reports the impulses of the most recent step.

## Snapshot and checksum

`ActiveContactSnapshot` and `ContactEventSnapshot` gain `normalImpulse` and `tangentImpulse` (`omitzero`), and `SnapshotVersion` is 11; `Restore` still reads versions 1 through 10, which restore with zero impulses. `Checksum` never hashes the reported impulses: they are outputs that never feed back into the simulation, so the golden trajectory hashes of `physics3d`, `vehicle3d` and `netplay` stay unchanged.

## Alternatives considered

- **Report the maximum per-point impulse or the last substep's value.** That matches the solver's internal cache, but a substepped step spreads one impact over several substeps and the issue's acceptance is the step's momentum transfer m*sqrt(2gh)*(1+e), so the sum over points and substeps is reported.
- **Hash the impulses in `Checksum`.** The documentation calls the checksum the complete state, but hashing derived output would change every cross-architecture golden hash without detecting any desync the hashed warm-start cache and poses do not already catch.
- **Report a weight-based impulse for sleeping pairs.** A sleeping body resting on the ground physically receives m*g*dt each step, but the solver applies nothing and impact consumers want zero for resting contacts, so a skipped pair reports zero.

## Consequences

- Impact sounds, damage and breakables can read the impulse from the event, and the momentum each event reports equals the momentum change the step gave the body beyond gravity (`TestContactImpulseOnDrop`, `TestContactImpulseFriction`, `TestContactImpulseContinuousCollision`).
- Shock propagation in tall or high-mass-ratio stacks pushes only the upper body and records nothing in the manifold, so its one-sided correction is not part of the reported impulse.
- Every awake body-body manifold costs one extra map lookup and store per substep; static triangle-mesh, heightfield and voxel contacts still emit no events and so report no impulse.
- Snapshots that contain contacts grow by the two fields, and version 11 snapshots are refused by older builds.
