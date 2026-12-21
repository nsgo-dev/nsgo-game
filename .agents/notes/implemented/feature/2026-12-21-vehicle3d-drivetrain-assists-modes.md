# Agent Note: Vehicle 3D Differentials, Multi-Gear Transmission, Driver Assists, and Tracked / Motorcycle Controllers

Status: implemented

## Problem

`pkg/vehicle3d` previously supported only a single-gear wheeled car with uniform torque split across `Drive` wheels (#4382):

1. `Vehicle.Step` divided `EngineForce` evenly by `v.nDrive` regardless of per-wheel load or traction, making open, limited-slip (LSD), and locked axle/center differentials impossible.
2. Propulsion used a linear `EngineForce * (1 - speed/MaxSpeed)` ramp without gear ratios, final drive, automatic/manual shifting, clutch disengagement, engine RPM, or configurable torque curves.
3. Tires had no ABS brake modulation, TCS drive-torque limiting, or ESC yaw-rate stabilization.
4. Tracked (tank) differential-drive vehicles with coupled belts and two-wheel lean-stabilized motorcycles had no controllers.

Any extension must preserve 100% backwards compatibility for existing `Config` values and YAML files (including the cross-architecture golden hash in `TestVehicleGoldenTrajectory`), zero per-step heap allocations in `Vehicle.Step`, and zero arm64 FMA contractions enforced by [the arm64 FMA guard](../../implemented/bug-fix/2026-12-20-physics3d-arm64-fma-4189.md).

## Decision

### Optional extended pipeline with exact legacy fast path (`pkg/vehicle3d/vehicle.go`, `pkg/vehicle3d/config.go`)

- `Config` adds optional `omitempty` YAML fields: `Differentials []DifferentialConfig`, `Transmission *TransmissionConfig`, `Assists *AssistsConfig`, `Track *TrackConfig`, and `Motorcycle *MotorcycleConfig`. `Track` is mutually exclusive with `Motorcycle`, `Differentials`, and `Assists`; `Motorcycle` requires exactly 2 wheels; all new fields are strictly validated in `Config.Validate()` and deep-copied in `New` and `Config()`.
- When none of the five optional fields are configured (`!v.hasExtendedFeatures()`), `Vehicle.Step` executes the unchanged legacy single-gear tire loop and `Vehicle.Checksum()` writes only the v1 header/body/wheel stream, preserving `TestVehicleGoldenTrajectory` bit-for-bit.
- When any optional feature is configured, `Vehicle.Step` runs `stepExtendedTires` using preallocated per-wheel scratch slices on `Vehicle` (0 allocs/step) and `Vehicle.Checksum()` appends an `"ext.v1"` section covering every new dynamic field (`gear`, `rpm`, `clutch`, `shiftTimer`, `shiftCooldown`, `assistState`, `leftTrackSpeed`, `rightTrackSpeed`, `leanAngle`, `targetLean`, and per-wheel `SlipRatio`/`DriveImpulse`). `Snapshot`/`Save`/`Restore` serialize, validate (gear bounds, finite floats, `[0, 1]` clutch, non-negative timers, with clean legacy v1 upgrade), and restore all extended state.

### Differentials (`pkg/vehicle3d/drivetrain.go`)

- `distributeDifferentials` allocates total drive impulse across `Differentials` using normalized `TorqueSplit` (or equal shares when all splits are 0), then resolves each `(LeftWheel, RightWheel)` pair against per-wheel traction capacities `cap = Friction * SuspensionForce * h`:
  - **Open** (`!Locked && LimitedSlipRatio <= 1`): caps the higher-grip wheel at the lower-grip wheel's capacity (`total ≈ 2 * cap_low`) while letting the low-grip wheel slip and report `Sliding`.
  - **LSD** (`!Locked && LimitedSlipRatio > 1`): allows the higher-grip wheel up to `min(axle - cap_low, LimitedSlipRatio * cap_low)`.
  - **Locked** (`Locked == true`): transfers unused torque past `cap_low` directly to the higher-grip wheel up to `axle - cap_low`, enabling traction even when one wheel is on ice or airborne.

### Multi-gear transmission (`pkg/vehicle3d/drivetrain.go`)

- `stepTransmission` tracks `Gear()` (`-1` reverse, `0` neutral, `1..N` forward), `EngineRPM()`, `Clutch()`, `Shifting()`, and shift cooldown. Auto mode shifts on `ShiftUpSpeed`/`ShiftDownSpeed` when configured or on `ShiftUpRPM`/`ShiftDownRPM` (defaulting to 85% and 35% of the `[MinRPM, MaxRPM]` band) with hysteresis and `ShiftCooldown`; manual mode holds the gear selected via `SetGear`/`ShiftUp`/`ShiftDown`.
- `torqueAtRPM` linearly interpolates `TorqueCurve` (clamped at endpoints) or evaluates a smooth bell curve scaled by `PeakTorque` (falling back to `EngineForce`-derived torque when both are omitted), with a soft rev limiter at `MaxRPM`.

### ABS, TCS, and ESC driver assists (`pkg/vehicle3d/drivetrain.go`)

- **ABS**: above `MinSpeed`, gates modulation on impending or measured braking slip exceeding `ABSConfig.SlipThreshold` and caps longitudinal braking impulse to `min(ReleaseFactor * maxJ, sqrt(maxJ² - latReserve²))` so wheels stay rolling (`SpinSpeed > 0`, bounded `SlipRatio`) and keep lateral steering grip. Without ABS in extended mode, over-braked wheels blend toward pure sliding kinetic friction opposite to their contact velocity vector, losing steering bite as real locked tires do.
- **TCS**: cuts per-wheel drive impulse up to `MaxCut` when impending or sign-matched measured drive slip exceeds `SlipThreshold`, reducing wheelspin and reporting `TCSActive`/`TCSCut`.
- **ESC**: compares `AngVel · up` against a grip-capped signed bicycle-model target yaw rate `(speed / wheelbase) * detmath.Tan(steer)` when planar speed exceeds `MinSpeed`. Beyond `Deadzone`, ESC scales back drive torque and applies corrective outer-wheel braking (selecting the wheel side opposing `yawErr` according to the sign of each wheel's longitudinal velocity `wheelVf`, skipping near-zero `wheelVf`) prioritized inside the friction circle so heavy lateral slip cannot drown out the stabilizing yaw moment, including while reversing or past a 90° spin-out.

### Tracked and motorcycle controllers (`pkg/vehicle3d/drivetrain.go`, `pkg/vehicle3d/vehicle.go`)

- **Tracked (`TrackConfig`)**: mixes throttle and steer into left/right track commands (`leftCmd`, `rightCmd`), engaging equal-and-opposite counter-rotating neutral-steer pivot turns below `PivotSpeedThreshold` (and waking a sleeping chassis on `Steer != 0`). Each belt integrates one coupled angular velocity (`TrackSpeeds()`) damped by `TrackInertia` and drives all road wheels on that belt in lockstep, even when individual road wheels momentarily lose contact.
- **Motorcycle (`MotorcycleConfig`)**: computes current roll `LeanAngle()` via `detmath.Atan2`, derives a centrifugal-balance `TargetLeanAngle()` smoothed by `LeanSmoothing`, applies speed-attenuated steering with a brief outward counter-steer offset above `CounterSteerSpeed`, and stabilizes roll via an inertia-scaled PD torque about the chassis forward axis. While upright (`up.Y > 0.25`), suspension rays cast along the pitch-only unleaned vertical so rounded motorcycle tires maintain ground contact through deep corner lean angles.

## Alternatives considered

### Always routing all vehicles through `stepExtendedTires`

Unifying legacy and extended tire calculations into one code path would avoid branching on `v.hasExtendedFeatures()` in `Vehicle.Step` and `Vehicle.Checksum()`. Rejected because extended mode models wheel lockup, wheelspin, and additional floating-point operations that alter rounding and checksums for `ReferenceConfig()`, breaking `TestVehicleGoldenTrajectory` (`0xafac4445d8180189`) and changing handling for existing callers who did not opt into differentials, transmission, assists, or new vehicle modes.

### Separate `TrackedVehicle` and `Motorcycle` structs instead of optional `Config` modes

Building standalone controller types would keep `Vehicle` smaller, but callers would have to duplicate race checkpoint registration, ghost recording, `Controls`, `WheelTransform`, and `Snapshot`/`Restore` wiring across three types. Sharing `Vehicle`'s suspension, contact, telemetry, and snapshot pipeline keeps one uniform API and one YAML config format.

### Casting motorcycle wheel rays strictly along chassis `down`

Casting along tilted chassis `down` matches four-wheel cars, but a two-wheel motorcycle leaning 35°–45° extends the ray distance to flat ground by `1 / cos(lean)` (~1.22–1.41x), lifting the tire off the road mid-corner unless suspension travel is artificially inflated. Casting along the pitch-only unleaned vertical preserves ground contact at high lean while still tilting correctly on ramps and slopes.

## Consequences

- **Benefits**: `pkg/vehicle3d` supports open/LSD/locked differentials, AWD torque splits, automatic/manual multi-gear transmissions with RPM and torque curves, measurable ABS/TCS/ESC assists, neutral-steer tracked vehicles, and lean-stabilized motorcycles — all pure Go, YAML round-trippable, deterministic across `Snapshot`/`Restore`/`Checksum`, arm64 FMA-free, and zero-allocation per `Step`.
- **Costs**: `Vehicle` carries preallocated scratch slices and extended runtime fields even for simple cars, and `Vehicle.Step` maintains two tire-loop branches (legacy fast path vs extended path) so existing configs stay bit-identical.
