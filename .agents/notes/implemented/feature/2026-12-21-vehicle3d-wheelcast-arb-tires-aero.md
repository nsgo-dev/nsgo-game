# Agent Note: Vehicle 3D Swept Wheel Casts, Anti-Roll Bars, Surface Friction, Slip Telemetry, Ackermann Steering, Slip-Curve Tires, and Aero Downforce

Status: implemented

## Problem

After [the drivetrain, assists, and vehicle modes extension](2026-12-21-vehicle3d-drivetrain-assists-modes.md) landed, `pkg/vehicle3d` still had four vehicle-dynamics gaps (#4379):

1. Wheels cast only single rays (`RaycastFirstLayerFilter`), causing low-bumper vehicles to snag on curbs and drop into narrow road cracks instead of sweeping a wheel sphere or cylinder.
2. Suspension springs acted independently per wheel with no paired left-right anti-roll bar stiffness transfer, forcing overly stiff vertical springs to control body roll.
3. Ground static collider hits (`TriMesh`, `Heightfield`, `Voxel`) and collider friction coefficients were discarded, with no `SurfaceResolver` hook for surface-specific grip, rolling resistance, or material indices, and `Wheel` lacked `SlipAngle` and `SkidIntensity` telemetry.
4. Steering applied identical parallel angles at fixed `MaxSteerAngle` regardless of speed, tires used a flat Coulomb clamp rather than a slip-ratio/slip-angle grip curve, and aerodynamics modeled drag without downward aerodynamic load.

All additions must keep `ReferenceConfig()` and `TestVehicleGoldenTrajectory` (`0xafac4445d8180189`) bit-identical, maintain zero heap allocations per `Vehicle.Step`, and emit zero arm64 FMA contractions under [the arm64 FMA guard](../../implemented/bug-fix/2026-12-20-physics3d-arm64-fma-4189.md).

## Decision

### Swept sphere and cylinder wheel casts (`pkg/vehicle3d/dynamics.go`, `pkg/vehicle3d/config.go`)

- `Config.WheelCast` selects `"ray"` (default when empty), `"sphere"` (`WheelCastSphere`), or `"cylinder"` (`WheelCastCylinder`, using `WheelConfig.Width` >= `0.001` when non-zero, or `max(0.6 * Radius, 0.001)` when 0).
- Sphere and cylinder casts call `physics3d.World.ShapeCastWith` with `IgnoreBody: v.Body` and `IgnoreTriggers: true`, sweeping from `anchor + suspUp * (0.5 * Radius)` downward by `RestLength + 0.5 * Radius` and recovering `SuspensionLength = clamp(hit.Distance - 0.5 * Radius, 0, RestLength)`. Starting half a radius inside the ignored chassis wheel well prevents `T == 0` vertical-face overlaps on climbable curbs; when the earliest hit is a vertical side wall or overhang (`hit.Normal · suspUp <= 0.05`), `shapeCastGround` falls back to `world.ShapeCastAllWith` and selects the earliest upward-facing ground hit so grazing a guardrail never drops the road beneath the wheel.
- Cylinder casts align the wheel axle along local `X`, oriented by chassis rotation composed with the wheel's steered `SteerAngle` about chassis `Y`.

### Anti-roll bars (`pkg/vehicle3d/dynamics.go`, `pkg/vehicle3d/config.go`)

- `Config.AntiRollBars` pairs distinct, non-duplicated `(LeftWheel, RightWheel)` indices with `Stiffness` (N/m); mutually exclusive with `Motorcycle`.
- After computing per-wheel spring-damper `SuspensionForce`, `applyAntiRollBars` transfers `Stiffness * (compL - compR)` positively to the more compressed grounded wheel and negatively to the less compressed grounded wheel (clamped to `[0, MaxForce]`), before applying suspension impulses and tire normal loads. Symmetric two-wheel bumps yield `compL - compR == 0` and zero extra vertical stiffness; airborne wheels never receive phantom upward forces.

### Per-surface friction, static collider metadata, and slip telemetry (`pkg/vehicle3d/dynamics.go`, `pkg/vehicle3d/vehicle.go`, `pkg/vehicle3d/drivetrain.go`)

- `Wheel` exposes `GroundTriMesh`, `GroundHeightfield`, `GroundVoxel`, `MaterialIndex`, `SlipAngle` (in `(-pi/2, pi/2)` via `detmath.Atan2`, smoothly tapered to 0 below 0.25 m/s), and `SkidIntensity` (in `[0, 1]` combining friction overload, `SlipRatio`, and `SlipAngle`, gated by wheel motion).
- Collider friction is opt-in: without `Vehicle.SurfaceResolver` the per-wheel friction scale stays `1.0`, so ground friction a scene tunes for chassis contacts (the racing3d template's `0.8` road) or a frictionless `0` floor leaves tire grip and existing handling unchanged (`TestGroundColliderFrictionRequiresSurfaceResolver`).
- Setting `Vehicle.SurfaceResolver` receives a stack-allocated `SurfaceHit` and returns `SurfaceProperties{FrictionScale, RollingResistance, MaterialIndex}`; `DefaultSurfaceProperties(hit)` normalizes raw collider friction (`Body.Material.Friction`, `Body.Friction`, `TriMesh.Friction`, `Heightfield.Friction`, or `Voxel.Friction`) relative to `physics3d`'s default `0.5` (`rawFriction / 0.5`), so `0.05` ice drops effective tire grip to `0.1x`; assigning `car.SurfaceResolver = vehicle3d.DefaultSurfaceProperties` turns that on for every contact.

### Ackermann steering, speed-sensitive steering, slip-curve tires, and aero downforce (`pkg/vehicle3d/dynamics.go`, `pkg/vehicle3d/drivetrain.go`)

- `Config.Ackermann` in `[0, 1]` blends parallel steering toward geometric Ackermann per-wheel angles `atan2(wheelbase_i, max(R ± x_i, 0.25))` using `detmath.Tan` and `detmath.Atan2`, precomputing each wheel's wheelbase distance from the non-steered axle in `initExtended`.
- `Config.HighSpeedSteerFactor` linearly attenuates `MaxSteerAngle` toward that factor at `MaxSpeed`; `Config.SteerCurve` (at least 2 strictly ascending `(Speed, Scale)` points) overrides it with piecewise-linear interpolation.
- `Config.TireCurve` (mutually exclusive with `Track`) routes through `stepExtendedTires`, scaling longitudinal traction thresholds consistently by `LongitudinalPeakGrip` across differentials, TCS, ABS, lockup/wheelspin detection, and fallback slip estimation, then evaluating smoothstep peak-to-slide grip multipliers for longitudinal slip ratio and lateral slip angle inside a combined friction ellipse (preserving ESC longitudinal priority and setting `SlipRatio = ±1` on zero-friction contacts).
- `Config.Downforce` applies `Downforce * forwardSpeed²` along chassis `down` whenever `forwardSpeed > 0`, increasing suspension compression and normal load at speed without pulling vertically falling airborne vehicles downward.

### Snapshot, Restore, and Checksum compatibility (`pkg/vehicle3d/snapshot.go`)

- `WheelSnapshot` adds `omitempty` JSON fields `GroundTriMeshID`, `GroundHeightfieldID`, `GroundVoxelID`, `MaterialIndex`, `SlipAngle`, and `SkidIntensity`. `Restore` strictly validates finite floats, `[0, 1]` `SkidIntensity`, and non-negative collider IDs, verifies every referenced static collider ID exists in `world` before mutating `v`, and relinks static collider pointers from `world.TriMeshes()`, `world.Heightfields()`, and `world.VoxelColliders()`.
- `Vehicle.Checksum()` preserves the v1 stream and `"ext.v1"` drivetrain stream unchanged, and appends `"ext.v2"` covering static ground collider IDs and all slip/skid telemetry whenever any new dynamics feature or `SurfaceResolver` is active (`hasExtendedDynamics()`).

## Alternatives considered

### Starting sphere and cylinder wheel casts directly at `anchor` without an upward offset

Casting directly from `anchor` by `RestLength` is simpler, but when a wheel approaches a curb taller than `anchor.Y - Radius`, the sphere/cylinder overlaps the curb's vertical front face at `T == 0` with a horizontal normal (`Normal · suspUp ≈ 0`), causing either side-wall rejection or an instantaneous full-compression spike. Starting `0.5 * Radius` above `anchor` inside the ignored chassis body sweeps climbable curbs cleanly from above while still rejecting tall vertical walls.

### Multiplying tire friction directly by raw collider friction (`wc.Friction * colliderFriction`)

Using raw collider friction without normalization would halve grip on every existing scene built with `physics3d.NewStaticBody` / `NewTriMeshCollider` (whose default friction is `0.5`) and break `TestVehicleGoldenTrajectory`. Normalizing by `defaultColliderFriction = 0.5` keeps default-friction scenes bit-identical inside `DefaultSurfaceProperties`.

### Applying normalized collider friction to every vehicle by default

Scaling grip whenever no resolver is set silently retuned every scene whose ground friction is not `0.5`: the racing3d template's `0.8` road gave every car `1.6x` grip and a different AI racing line, and a frictionless `0` floor (used so the chassis box slides) stopped cars from driving at all. Gating the scale on `SurfaceResolver` keeps v1 handling for existing scenes while `DefaultSurfaceProperties` remains a one-line opt-in.

### Folding `ext.v2` telemetry unconditionally into the v1 checksum stream

Hashing `GroundTriMesh`, `SlipRatio`, `SlipAngle`, and `SkidIntensity` unconditionally would invalidate the cross-architecture golden checksum `0xafac4445d8180189` on `TestVehicleGoldenTrajectory` (which drives `ReferenceConfig()` over a `TriMesh` ramp). Gating `"ext.v2"` on `hasExtendedDynamics()` keeps legacy golden hashes intact while giving full deterministic coverage to every vehicle using the new dynamics features.

## Consequences

- **Benefits**: `pkg/vehicle3d` gains curb-climbing/crack-bridging sphere and cylinder wheel sweeps, roll-reducing anti-roll bars that leave symmetric bumps untouched, opt-in collider friction and custom `SurfaceResolver` overrides and static collider/slip/skid telemetry, geometric Ackermann and speed-sensitive steering, peak-to-slide slip-curve tires, and speed-squared aero downforce — all deterministic, zero-allocation per step, YAML round-trippable, and arm64 FMA-free.
- **Costs**: `Vehicle` allocates three additional per-wheel scratch slices (`ackermannWheelbase`, `wheelSurfaceScale`, `wheelRolling`), and `Vehicle.Checksum()` maintains layered `"ext.v1"` and `"ext.v2"` suffixes so legacy v1 and PR #4494 checksums remain stable.
