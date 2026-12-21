# Agent Note: Burn fuel into flame, heat and smoke inside fluid3d

Status: implemented

## Problem

`pkg/fluid3d` called itself a smoke and fire simulator, but fire was only temperature: the domain advected density and temperature and had no fuel, reaction or flame fields. Kiln's `smokesim` carried its own fuel and flame grids and advected them with the domain's velocity, duplicating advection and unable to feed the burn's heat back into the solve (#4035).

## Decision

- **Opt-in by `Config.ReactionSpeed > 0`** (`Config.FireEnabled`). Only then does `NewDomain` allocate `fuel`, `fuel2` and `flame`; with the grids nil, `Hash` writes nothing extra and the advection loop's single hoisted `hasFuel` branch skips them, so existing configs keep the golden `goldenHash48Steps` digest.
- **Fuel is a third advected scalar** in `execAdvectScalars`, using the same trilinear back-trace and open-boundary rule as density and temperature, and is injected by `Source.Fuel` (rate per second, times dt and falloff) like `Source.Rate`. Domains without fire ignore `Source.Fuel`.
- **Burn pass (`execBurn`, `jobBurn`) runs last in each substep**, after decay: a cell with fuel and temperature at or above `Ignition` burns `min(fuel, ReactionSpeed * dt)`, adding `burnt * FlameSmoke` density and `burnt * FlameHeat` temperature. Running after cooling means every flaming cell ends the substep at or above ignition. The burn is absolute per second, as in Mantaflow, so a cell's fuel runs out in finite time instead of decaying asymptotically.
- **Flame is not advected state**: each burn pass rewrites it as `burnt / (ReactionSpeed * dt)` in [0, 1], so it marks exactly the burning front and drops to zero as the fuel runs out. It is still snapshotted and hashed so `Flame()` survives `Restore`.
- **Snapshots carry `Fuel` and `Flame`** (nil without fire); `Restore` refuses a snapshot whose fire grids do not match the domain's.

## Alternatives considered

- **A separate `Fire` sub-struct or boolean switch**: one more name for the same opt-in; a zero `ReactionSpeed` already means nothing burns.
- **Proportional (exponential) burn, `fuel * k dt / (1 + k dt)`**: substep-stable like the existing source blends, but fuel never reaches zero, so the flame would linger at a vanishing level instead of going out.
- **Advecting the flame and decaying it**: smoother tongues, but flame would drift out of the burning region, which the issue's acceptance rules out, and it adds a fifth advected grid.
- **Flame expansion (a divergence source in the pressure solve)**: not in the proposal; heat already feeds buoyancy through `HeatBuoyancy`.

## Consequences

- **Benefits**: a fuel source above ignition yields a thin flame sheet at the burning front and a smoke plume above it; the burn's heat lifts the plume through the existing heat buoyancy.
- **Costs and known limits**: fuel carried into cells that cooled below ignition stays unburnt until something reheats it. `render3d.FogVolumeDensity` does not expose the flame grid; renderers still drive emission from temperature. Scene `smokeDomain` exposes fuel and flame since #4173 ([2026-12-21-scene-smokedomain-fuel-replace-4173.md](2026-12-21-scene-smokedomain-fuel-replace-4173.md)).
- **Verification**: `pkg/fluid3d/fire_test.go` (`TestDomainFuelBurnsIntoConfinedFlameAndSmoke`, `TestDomainFuelBelowIgnitionDoesNotBurn`, `TestDomainFireDeterministicAndRestorable`, `TestDomainFuelIgnoredWithoutFire`) and the new `TestConfigValidation` cases; `TestDomainDeterminism48Steps` keeps the pre-existing golden hash.
