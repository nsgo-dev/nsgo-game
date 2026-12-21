---
title: vehicle3d
description: Cars with suspension and tires, checkpoints, lap times and ghosts.
group: 3D & Real-Time
order: 104
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
```

Raycast and swept-shape cars on a [`physics3d`](physics3d.md) world: wheel colliders (ray, sphere or cylinder), spring-damper suspension with anti-roll bars, per-surface friction, slip-curve tires, Ackermann and speed-sensitive steering, aerodynamic downforce and a car controller, plus race checkpoints, lap times and ghost replays.

## Model

A `Vehicle` is one dynamic `physics3d.Body`, the chassis, whose `Pos` is the center of mass, plus a list of wheels. Wheels have no bodies of their own: every fixed step, `Vehicle.Step` casts one ray (or sweeps a wheel sphere or steered cylinder via `WheelCast`) per wheel from its anchor along the chassis' down axis, so each wheel costs one query and swept modes climb low curbs and bridge narrow cracks cleanly.

For each wheel that touches the ground, a step:

1. **Suspension**: turns the cast compression into a spring-damper force, `Stiffness * compression - Damping * extension speed`, transfers left-right roll load across any configured `AntiRollBars`, never pulling and capped by `MaxForce`, and pushes the chassis up at the anchor.
2. **Tires**: scales tire friction by the `SurfaceResolver` result when one is set (friction scale, rolling resistance and material index), computes longitudinal and lateral impulses, and limits them to a friction circle or slip-curve friction ellipse (`TireCurve`). Each wheel reports `Sliding`, `SlipRatio`, `SlipAngle`, `SkidIntensity` and its struck ground collider (`Ground`, `GroundTriMesh`, `GroundHeightfield`, `GroundVoxel` and `MaterialIndex`).
3. **Reaction**: applies the opposite impulses to a dynamic body under the wheel, so a car can push a crate or a platform it drives over.

Every wheel's tire impulse is computed from the same chassis state and applied afterwards, so the result does not depend on wheel order and a symmetric car drives straight. Aerodynamic drag (`Drag * speed²`) and optional downforce (`Downforce * forwardSpeed²` along the chassis' down axis) then act on the chassis, and `World.Step` integrates it.

Cars face `-Z` in local space, with `+X` to the right and `+Y` up, matching [3D Models from Blender](3d-models-blender.md).

## Driving a car

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 200, Y: 1, Z: 200}}),
	physics3d.Vec3{Y: -1},
))
car, err := vehicle3d.New(world, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
if err != nil { ... }

controls := vehicle3d.DefaultControls()
loop := &gameloop.Loop{Update: func(dt time.Duration) {
	actions.Step()
	car.SetInput(controls.Read(actions))
	car.Step(world, dt)
	world.Step(dt)
}}
```

Call `Vehicle.Step` once per fixed step, before `World.Step`. `Input` holds `Throttle` in `[-1, 1]` (negative reverses), `Brake` in `[0, 1]`, `Steer` in `[-1, 1]` (positive steers right) and `Handbrake`; `SetInput` clamps each axis and treats NaN as 0, and the input stays in effect until it is set again. Steering eases toward the requested angle at `SteerRate`, and the engine force fades to zero at `MaxSpeed`.

`Controls` names the axes and action a car reads (by default `"throttle"`, `"brake"`, `"steer"` and `"handbrake"`), so the same code drives a car from live `*input.Actions`, a `replay.Recorder` while recording, or a `replay.Player` while playing back.

To read the car's state:

- `Speed()` is the signed speed along `Forward()`, negative while reversing; `Up()` is the chassis' up axis, such as to detect a roll-over.
- `Grounded()` counts the wheels touching the ground, and each `Wheels[i]` reports `Contact`, `ContactPoint`, `ContactNormal`, `Ground`, `GroundTriMesh`, `GroundHeightfield`, `GroundVoxel`, `MaterialIndex`, `SuspensionLength`, `SuspensionForce`, `SteerAngle`, `SpinSpeed`, `SpinAngle`, `Sliding`, `SlipRatio`, `SlipAngle`, `SkidIntensity` and `DriveImpulse`.
- Set `SurfaceResolver` on a `Vehicle` to map any `SurfaceHit` (body, static collider, point, normal and collider friction) to per-contact `SurfaceProperties` (`FrictionScale`, `RollingResistance`, `MaterialIndex`); without a resolver, ground collider friction does not affect tire grip. Set it to `DefaultSurfaceProperties` (or call it inside your own resolver) to scale grip by collider friction normalized to physics3d's default (`0.5 -> 1.0`).
- `WheelTransform(i)` returns wheel `i`'s world-space center and orientation, including steering and spin, for drawing its mesh, whose axle is its local X axis.
- `Reset(pos, rot)` teleports the car, stops it and clears its wheels, drivetrain, assists and controller state, such as to respawn at a checkpoint.
- `Config()` returns a copy of the car's tuning. The tuning is fixed for the car's lifetime, and each `Wheels[i].Config` is a copy for reading; to drive with different tuning, create a new `Vehicle`.
- When optional subsystems are configured, `Gear()`, `EngineRPM()`, `Clutch()`, `Shifting()`, `SetGear(g)`, `ShiftUp()` and `ShiftDown()` control and inspect the transmission; `Assists()` reports active ABS/TCS/ESC interventions; `TrackSpeeds()` returns coupled left/right track belt angular velocities; `LeanAngle()` and `TargetLeanAngle()` report motorcycle lean.

`RayMask` selects the layers wheel rays hit; trigger bodies and the chassis itself are always skipped, so checkpoints do not hold a car up. A settled car sleeps like any other body and wakes when `SetInput` gives it throttle, brake, steering or handbrake. A held throttle keeps it awake, such as while pushing against a wall, while a held brake or handbrake lets it sleep.

## Car files

A car's tuning is a `Config`, written as versioned YAML. `ParseConfig` decodes and validates it, refusing unknown fields and trailing documents; `EncodeConfig` writes deterministic 2-space YAML that `ParseConfig` reads back unchanged. Lengths are meters, masses kilograms, forces newtons and angles degrees, and positions are in chassis space relative to the center of mass.

```yaml
version: 1
name: reference
mass: 1200
chassisHalfExtents: [0.9, 0.3, 2]
chassisOffset: [0, 0.2, 0]
engineForce: 6000
reverseForce: 3000
maxSpeed: 40
maxReverseSpeed: 8
brakeForce: 12000
handbrakeGrip: 0.4
maxSteerAngle: 30
steerRate: 120
drag: 0.4
rollingResistance: 0.015
rollInfluence: 0.1
angularDamping: 0.5
wheels:
  - name: front-left
    anchor: [-0.8, -0.1, -1.3]
    radius: 0.35
    restLength: 0.3
    stiffness: 30000
    damping: 4000
    maxForce: 20000
    friction: 1.2
    steer: true
    brake: true
  # front-right, rear-left and rear-right follow; the rear wheels set drive and handbrake instead of steer.
```

| Field | Meaning |
| --- | --- |
| `mass`, `chassisHalfExtents` | Chassis mass and collision box half sizes, all `> 0` |
| `chassisOffset` | Moves the box relative to the center of mass; a positive Y lowers the center of mass inside the box, which steadies the car |
| `engineForce`, `reverseForce` | Total drive force at full throttle and standstill, split over the drive wheels |
| `maxSpeed`, `maxReverseSpeed` | Speeds in m/s at which the drive force fades to zero |
| `brakeForce` | Total braking force at full brake, split over the brake wheels |
| `handbrakeGrip` | Lateral grip of handbrake wheels while the handbrake is held, in `[0, 1]`; lower values slide more |
| `maxSteerAngle`, `steerRate` | Largest steering angle in `[0, 80]` degrees and how fast steered wheels turn, in degrees per second |
| `ackermann`, `highSpeedSteerFactor`, `steerCurve` | Optional Ackermann steering blend in `[0, 1]` (inner wheel steers tighter than outer), linear high-speed steer attenuation in `(0, 1]`, or an ascending `[speed, scale]` curve overriding `highSpeedSteerFactor` |
| `drag`, `downforce`, `rollingResistance` | Aerodynamic drag (`Drag * speed²`), optional downward aero load (`Downforce * forwardSpeed²`), and rolling resistance as a fraction of each wheel's load |
| `rollInfluence` | How much lateral tire force rolls the chassis, in `[0, 1]`: 0 at the center of mass' height, 1 at the contact point |
| `angularDamping` | The chassis' `physics3d.Body.AngularDamping` |
| `wheelCast` | Optional wheel cast geometry: `"ray"` (default), `"sphere"` or `"cylinder"` |
| `wheels` | 1 to 32 wheels with unique names, in a fixed order |
| `anchor`, `radius`, `width`, `restLength` | Top of the suspension, wheel radius, optional tire width for `"cylinder"` casts (`0` defaults to `0.6 * radius`, non-zero `>= 0.001`) and unloaded suspension length |
| `stiffness`, `damping`, `maxForce` | Spring rate in N/m, damper rate in N·s/m and an optional force cap (0 leaves it uncapped) |
| `friction` | Tire friction coefficient: sets the tire's traction limit, scaled per contact by `SurfaceResolver` when one is set |
| `steer`, `drive`, `brake`, `handbrake` | Which inputs the wheel receives |
| `antiRollBars` | Optional paired axle anti-roll bars (`leftWheel`, `rightWheel`, `stiffness`) transferring roll-resisting load without stiffening symmetric two-wheel bumps; mutually exclusive with `motorcycle` |
| `tireCurve` | Optional longitudinal/lateral slip-curve tire model (`longitudinalPeakSlip`, `longitudinalPeakGrip`, `longitudinalSlideSlip`, `longitudinalSlideGrip`, `lateralPeakSlipAngle`, `lateralPeakGrip`, `lateralSlideSlipAngle`, `lateralSlideGrip`) scaling traction smoothly from peak grip to kinetic slide grip; mutually exclusive with `track` |
| `differentials` | Optional axle/center differentials (`leftWheel`, `rightWheel`, `torqueSplit`, `limitedSlipRatio`, `locked`): values `<= 1` act open, `> 1` act as an LSD with that torque-bias ratio, and `locked` locks the axle |
| `transmission` | Optional multi-gear gearbox (`mode`: `"auto"`/`"manual"`, `gearRatios`, `reverseRatio`, `finalDrive`, `minRPM`, `maxRPM`, `shiftUpRPM`, `shiftDownRPM`, `shiftUpSpeed`, `shiftDownSpeed`, `shiftTime`, `shiftCooldown`, `torqueCurve`, `peakTorque`, `efficiency`) |
| `assists` | Optional electronic driver assists (`abs`, `tcs`, `esc`) acting on wheel slip and chassis yaw rate |
| `track` | Optional tracked (tank) controller (`leftWheels`, `rightWheels`, `turnTorqueScale`, `pivotSpeedThreshold`, `trackInertia`, `lateralGripScale`) with coupled belt speeds and neutral-steer pivot turns; mutually exclusive with `motorcycle`, `differentials`, `assists` and `tireCurve` |
| `motorcycle` | Optional two-wheel motorcycle controller (`maxLeanAngle`, `leanSpring`, `leanDamping`, `leanSmoothing`, `counterSteerSpeed`, `counterSteerGain`, `minSteerFactor`) requiring exactly 2 wheels, with PD roll stabilization and counter-steering; mutually exclusive with `track` and `antiRollBars` |

`ReferenceConfig()` returns the reference car: a 1200 kg rear-wheel-drive hatchback with about 0.5 g of acceleration, 1 g of braking and a 40 m/s top speed. Its file is `vehicle3d/testdata/reference_car.yaml`.

## Races and laps

A race is an ordered list of checkpoint triggers. `AddCheckpoint` adds an axis-aligned static trigger body to the world, `AddCheckpointAt` places one with an orientation so a gate spans an angled straight cleanly, and `NewRace` tracks racers through them for a number of laps:

```go
gate := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 7, Y: 2, Z: 0.5}})
angled := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, math.Pi/4)
race, err := vehicle3d.NewRace(3,
	vehicle3d.AddCheckpoint(world, gate, start),
	vehicle3d.AddCheckpointAt(world, gate, sector1, angled),
	vehicle3d.AddCheckpoint(world, gate, sector2),
)
world.OnTrigger = race.Observe
racer := race.AddRacer(car.Body, "player")
race.OnLap = func(ev vehicle3d.LapEvent) { ... }

// Each fixed step:
race.Tick()
car.Step(world, dt)
world.Step(dt)
```

Checkpoint 0 is the start/finish line, and each checkpoint must be a different trigger body: a track that passes the same place twice, such as a figure eight's crossing, needs a trigger for each pass. A racer's first lap starts on the step it is added; it must enter checkpoints 1, 2, ... in order and then checkpoint 0 to complete a lap, and entering any other checkpoint is ignored, so cutting the track does not count. Times are counted in fixed steps: call `Tick` once per step, before `World.Step`, and multiply by the step duration for wall time.

Each `Racer` reports `Laps`, `Next`, `LastLap`, `BestLap`, `Finished` and `FinishStep`; `OnLap` receives a `LapEvent` for every completed lap, with whether it was the racer's best and final. `Standings()` orders racers: finished racers by finish step, then the rest by laps and checkpoints passed, ties in the order they were added. `Observe` ignores events that are not a checkpoint entry, so it can sit behind other trigger handlers.

## Track files

A circuit's checkpoint gates, optional default lap count and optional AI racing line can be stored as a versioned YAML `Track` (`version: 1`, JSON Schema `https://nsgo.games/schemas/vehicle3d-track.v1.json`). `ParseTrack` decodes and validates the file, refusing unknown fields, trailing documents, explicit `laps: 0`, and degenerate or explicit zero rotations; `EncodeTrack` and `(*Track).Encode` write deterministic 2-space YAML prefixed with `TrackSchemaComment` that `ParseTrack` reads back unchanged.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/vehicle3d-track.v1.json
version: 1
name: stadium
laps: 2
checkpoints:
  - name: start-finish
    center: [0, 1, 10]
    halfExtents: [7, 2, 0.5]
  - name: far-hairpin
    center: [15, 1, -35]
    halfExtents: [7, 2, 0.5]
    rotation: [0, 0.70710677, 0, 0.70710677]
racingLine:
  - position: [0, 0, 20]
    targetSpeed: 22
  - position: [15, 0, -35]
    targetSpeed: 13
```

| Field | Meaning |
| --- | --- |
| `name` | Optional track label |
| `laps` | Optional default lap count (`>= 1` when present; omitted defaults to `1` in `NewRaceFromTrack`) |
| `checkpoints` | 2 to 256 ordered box trigger gates; index 0 is the start/finish line |
| `checkpoints[].name` | Optional gate label |
| `checkpoints[].center`, `halfExtents` | Gate center `[x, y, z]` and positive box half-sizes `[hx, hy, hz]` in meters |
| `checkpoints[].rotation` | Optional orientation quaternion `[x, y, z, w]` (omitted defaults to identity `[0, 0, 0, 1]`) |
| `racingLine` | Optional ordered AI waypoints (up to 16384), each with `position` `[x, y, z]` in meters and optional `targetSpeed` in m/s (`>= 0`) |

`NewRaceFromTrack` validates a `Track`, spawns its rotated box triggers into the world via `(*Track).AddToWorld` (using `AddCheckpointAt`), and returns a `Race` configured for `track.Laps` (defaulting to `1` when omitted):

```go
track, err := vehicle3d.ParseTrack(data)
if err != nil { ... }
race, err := vehicle3d.NewRaceFromTrack(world, track)
if err != nil { ... }
world.OnTrigger = race.Observe
```

To override the lap count or inspect the trigger bodies directly, call `cps := track.AddToWorld(world)` and pass `cps...` to `NewRace`.

## Ghosts

A `Ghost` is a recorded lap: the chassis pose sampled every `Interval` steps, played back as a translucent rival. It is pose data, so playing it needs no physics.

```go
rec := &vehicle3d.GhostRecorder{Interval: 2}
// When the racer is added, the first lap's first frame:
rec.Record(car.Body.Pos, car.Body.Rot)
race.OnLap = func(ev vehicle3d.LapEvent) {
	rec.Finish(car.Body.Pos, car.Body.Rot) // the finish line, even between samples
	if ev.Best {
		best = rec.Ghost(60, ev.Steps)
	}
	rec.Reset()
}
// After each World.Step:
rec.Record(car.Body.Pos, car.Body.Rot)

// Drawing the ghost, with gameloop.Loop's draw alpha:
pos, rot := best.Pose(float64(step) + alpha)
```

Frame `i` is at step `i * Interval`, except that the last frame is at step `LapSteps` when it is set, so `Finish` ends a ghost exactly on the finish line even when the lap's step count is not a multiple of `Interval`. `Pose` interpolates positions linearly and orientations spherically between frames, and clamps steps outside the recording to its first or last frame.

Ghosts are text, like every file in this repository: `EncodeGhost` writes versioned YAML with each frame's position and rotation on a flow-style line of its own, and `ParseGhost` reads it back unchanged, refusing unknown fields, more than `MaxGhostFrames` frames (216000, an hour at 60 Hz), and a `lapSteps` that does not fall within the last `interval` before the last frame.

```yaml
version: 1
rate: 60
interval: 2
lapSteps: 812
frames:
  - p: [0, 0.62, 14]
    r: [0, 0, 0, 1]
  - p: [0, 0.62, 13.98]
    r: [0, 0, 0, 1]
  # ... 405 more frames, the last at step 812
```

To reproduce a drive exactly, such as for a bug report, record the car's input instead with `replay.NewRecorder(actions, seed, rate, controls.Actions(), controls.Axes())` and play it back through `replay.Player` into `Controls.Read`.

## Determinism

`Vehicle.Step` uses no maps, wall clock or randomness and visits wheels in `Config` order, and `physics3d` steps in a fixed order, so the same `Config`, start pose and per-step `Input` on the same world produce bit-identical poses, lap times and ghosts across runs on one platform. The package's acceptance test drives the reference car two laps around a test track (two 40 m straights joined by 15 m hairpins, with a speed bump) and checks that two runs end bit-identical; a second test records the drive with `replay`, round-trips the recording through its file format and replays it into a fresh world to the same end state.

## Limits

- The chassis collides as one box; tune `chassisHalfExtents`, `chassisOffset`, `rollInfluence`, `antiRollBars` and `angularDamping` for handling.
- Leave `tireCurve` unset for a flat friction circle, or configure `tireCurve` for peak-to-slide slip-curve grip; leave `transmission` unset for the simpler speed-fading engine force, or configure `transmission` for a multi-gear torque curve.
- Wheel casts test every body in the world in turn, as `physics3d` raycasts and shape casts do; keep large static scenery in triangle meshes, heightfields or voxel colliders.
