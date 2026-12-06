# Agent Note: Give cutscene kinematic bodies their per-step velocity

Status: implemented

## Problem

The cutscene `simulation` track (#3560) re-evaluates the timeline before each 60 Hz `World.Step` and copies every bound kinematic body's evaluated world pose into the body in `syncKinematicBodiesFromScene` (`pkg/cutscene/timeline_simulation.go`). It wrote `Pos` and `Rot` only and left `Vel` and `AngVel` at zero. The `physics3d` contact solver takes a kinematic body's motion from its velocity (`movingKinematic` in `pkg/physics3d/island.go`, `bodyKinematics` in `joints.go`), so an animated paddle only pushed dynamic bodies out of overlap through position correction and never passed on its speed: a crate it hit stopped touching it as soon as the paddle stopped. `scenemodel.Physics` already derives the velocity from the per-step delta, so the same scene behaved differently in the two runtimes.

## Decision

Before each fixed step, `syncKinematicBodiesFromScene(true)` sets `Vel` to the position delta from the body's current pose divided by the step and `AngVel` to `physics3d.AngularVelocityBetween(current, new, step)`, then moves the body. A pose that does not change gives zero velocity, so a mover that stops comes to rest.

At a clip's step 0 the world holds the scene's initial pose (each clip replays from the snapshot taken when the track was bound), which need not be where the tracks put the body at the clip start. Before the first step, `evalSimulations` therefore evaluates the tracks at the clip start and places kinematic bodies there with zero velocity (`syncKinematicBodiesFromScene(false)`), so the first step measures motion from the clip-start pose instead of reading the jump from the initial pose as a huge velocity. From any later cached snapshot the restored kinematic pose is already the pose at that step, because `World.Step` never integrates kinematic bodies, so seeking and stepping still produce the same world bit for bit.

The quaternion-delta helper moves from an unexported function in `pkg/scenemodel/physics.go` to the exported `physics3d.AngularVelocityBetween`, the inverse of `IntegrateQuat`, and both runtimes call it, so they derive angular velocity identically.

## Alternatives considered

- Measure step 1 from the body's initial pose, as `scenemodel.Physics` does for its first step. That is one evaluation cheaper, but a clip whose movers start away from their scene pose (an actor clip with `fromPos`, or a clip later in the timeline after earlier animation) would launch whatever they touch at the speed of a teleport.
- Copy the helper into `pkg/cutscene`. It avoids touching two packages, but two copies of a determinism-sensitive float computation can drift apart, and the point of the fix is that both runtimes agree.

## Consequences

Animated kinematic bodies in a cutscene now transfer momentum the way they do in `scenemodel.Physics`, and joint and contact solvers see their real motion. The first step of each clip with kinematic bodies costs one extra evaluation of the kinematic-relevant tracks. Worlds recorded by earlier versions of a cutscene change, which matters only for tests or goldens that encoded the old, momentum-free result.

`TestSimulationKinematicBodyCarriesTrackVelocity` checks the pusher's `Vel` and a spinner's `AngVel` after the first step and mid-clip, that both return to zero after the movers stop, that the launched crate slides beyond the stopped pusher, and that `Seek` matches stepped playback.
