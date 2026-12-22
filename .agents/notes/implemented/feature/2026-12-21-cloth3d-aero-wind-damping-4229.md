# Agent Note: Cloth3D Aerodynamic Wind, Seeded Turbulence, and Per-Sheet Damping

Status: implemented

## Problem

A `cloth3d` sheet's `wind` was a constant world-space acceleration added to every unpinned particle (#4229). It ignored the sheet's orientation and its velocity relative to the air, so a flag swung out once and hung still, and a sheet edge-on to the wind got the same push as one facing it. Every sheet used `physics3d.NewSoftWorld`'s damping of `0.02`, so a heavy tapestry and a light pennant could not be tuned apart, and there was no gust option to keep a flag fluttering. Exporters such as Kiln's `meshflag -engine nsgo` write flags and banners as `cloth3d` sheets and had no way to make them read as alive. The [scene cloth note](2026-12-06-scene-cloth3d-xpbd-3268.md) describes the component this extends.

## Decision

### `physics3d.AeroSurface` (`pkg/physics3d/xpbd_aero.go`)

- `SoftWorld.AeroSurfaces` lists triangle surfaces; a cloth passes `ClothGrid.Triangles()`. Tearing does not rewrite a surface's triangles, so a torn cloth copies `TearableMesh.Triangles` back.
- With positive `Drag` or `Lift`, `Wind` is an air velocity in m/s. Each substep, every triangle takes the air velocity relative to its mean particle velocity, `v`, and its unit normal `n`, and gets drag `½·AirDensity·Drag·A·|v|·(v·n)·n` and lift `½·AirDensity·Lift·A·|v|·(v·n)·(n − (n·v̂)·v̂)`, split evenly over its three particles. Both terms are unchanged when `n` flips, so the sheet is double-sided, and both vanish edge-on. `AirDensity` is `1.225` kg/m³ and the coefficients are dimensionless, as in NvCloth and Chaos Cloth.
- With `Drag` and `Lift` zero, `Wind` is an acceleration on every vertex of the surface, which keeps turbulence usable without the aerodynamic model.
- `Turbulence` adds a gust per axis: the mean of four sine waves travelling in seeded directions, with wavelengths in `[TurbulenceScale/1.5, TurbulenceScale/0.5)` and frequencies in `[0.5, 1.5)·TurbulenceFrequency`, drawn from `Seed` with splitmix64, so every axis stays within `±Turbulence`. Gusts are sampled once per `Step` at each vertex's position and at `SoftWorld.Elapsed`, a `time.Duration` that `Step` advances by `dt`; the temporal phase is reduced to one cycle before `detmath.Sin`, so long runs keep their precision.
- A vertex's aerodynamic acceleration in one substep is scaled down when `Σ(k·(Drag+Lift)/3)·invMass·h > 1` (with `k = ½·AirDensity·A·|v|` over its triangles), the point where the explicit push would overshoot the vertex's velocity relative to the air. Very light sheets in strong wind stay finite instead of exploding.
- All new arithmetic wraps every product that feeds an add or subtract in an explicit conversion, as [the arm64 FMA guard](../bug-fix/2026-12-20-physics3d-arm64-fma-4189.md) requires.

### Per-particle damping (`pkg/physics3d/xpbd.go`)

- `Particle.Damping` adds to `SoftWorld.Damping`. `Step` precomputes one factor per particle only when some particle has nonzero `Damping`; otherwise every particle uses the world factor, computed by the same expression as before.

### `cloth3d` fields (`pkg/sceneformat/cloth3d.go`, `pkg/scenemodel/cloth3d.go`)

- New fields: `drag`, `lift`, `turbulence` (all `>= 0`, default `0`), `turbulenceFrequency` (`> 0`, default `1`), `seed` (`>= 0`, default `0`) and `damping` (`>= 0`, default `0.02`, `sceneformat.DefaultCloth3DDamping`). `wind` keeps its name and becomes the air velocity when `drag` or `lift` is positive.
- A sheet with `drag`, `lift` or `turbulence` gets an `AeroSurface` that owns its wind, and its constant acceleration (`SoftWorld.Wind` or `Particle.Wind`) stays zero. An ungrouped sheet sets `SoftWorld.Damping` to `damping`; a contact group sets `SoftWorld.Damping` to `0` and puts each member's `damping` on its particles, the same split the group already uses for wind.
- `Cloth.SimulateTo` resets `SoftWorld.Elapsed` with the rest particles when it rewinds, so seeking replays gusts exactly.

## Unchanged scenes

A scene without the new fields builds no `AeroSurface` and has no particle damping on ungrouped sheets, so `Step` takes the old path. A contact group now stores `0.02` on each particle instead of in `SoftWorld.Damping`; `float64(0) + float64(float32(0.02))` equals `float64(float32(0.02))` exactly, so the factor is bit-identical. `TestGoldenSoftWorld3D` and the cloth drape goldens pass unchanged.

## Alternatives considered

- **A separate `airVelocity` field next to the acceleration `wind`**: explicit units per field, and both could apply at once. It doubles the wind settings every exporter and author has to reconcile, and the issue's acceptance speaks of "the wind" driving drag; one `wind` whose unit follows `drag`/`lift`, documented on the field, keeps a single knob.
- **Seeded value noise on a 4D lattice for turbulence**: the textbook gust field, but each sample needs 16 hashed corners per axis plus interpolation, against twelve `detmath.Sin` calls for the wave sum, which is smooth, bounded and contraction-free.
- **Sampling turbulence per substep or per triangle**: follows the cloth more closely within a step, but multiplies the sine work by the substep count or roughly doubles it; gusts at a few hertz barely change within a 60 Hz step.
- **Exposing `turbulenceScale` in `cloth3d`**: not asked for by the issue; the `AeroSurface.TurbulenceScale` default of 1 m suits flag-sized sheets, and code can still set it.

## Consequences

- With steady wind and no turbulence, drag alone lets a flag stream edge-on and settle, because the model has no vortex shedding; `turbulence` is what keeps it fluttering, and the docs say so. With `drag: 1` and `turbulence: 1.5` a 1.5 m flag pinned on its left edge still travels about 0.4 m per second after 10 s.
- `TestAeroSurface*`, `TestParticleDampingAddsToWorldDamping` and `ExampleAeroSurface` in `pkg/physics3d`, and `TestCloth3DAerodynamicWindKeepsFlagMovingAndIsSeeded`, `TestCloth3DDragDependsOnOrientation` and `TestCloth3DPerSheetDamping` in `pkg/scenemodel` cover the acceptance; `pkg/sceneformat` checks the fields' bounds, schema and round trip.
- `Step` allocates up to four particle-sized slices per call when a world has aero surfaces, and one more when any particle has its own damping.
