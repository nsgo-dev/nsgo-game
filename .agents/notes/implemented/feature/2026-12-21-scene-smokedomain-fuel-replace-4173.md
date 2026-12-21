# Agent Note: Expose fuel, flame, replace sources and pressure iterations in scene smokeDomain

Status: implemented

## Problem

`pkg/fluid3d` can burn fuel (`Config.ReactionSpeed`, `FlameSmoke`, `FlameHeat`), hold a source at a set density (`Source.Mode` `EmitReplace` with `Source.Density`) and change the pressure solve (`Config.PressureIterations`), but `sceneformat.SmokeDomainDoc` exposed none of it. Scene authors such as Kiln's `smokesim -engine nsgo` faked fire with heat burning out through `cooling` and recalibrated `rate` by re-running the domain (#4173). The issue also reported that a source object listed after its domain never emits.

## Decision

- **Fields mirror `fluid3d` one to one**: `smokeDomain.pressureIterations` (0 means 24, at most 128); `smokeDomain.fire.reactionSpeed`, `flameSmoke`, `flameHeat`; per source `mode` (`add`, the default, or `replace`), `density` and `fuel`. `scenemodel.newSmokeDomain` copies them into `fluid3d.Config`, and `collectActiveSources` into `fluid3d.Source`.
- **`fire.ignition` is shared**: the same value gates render emission and combustion, so a scene cannot show flame below the temperature at which its fuel burns. Combustion follows the `fire` block even when `intensity` is 0, so an unlit fire still turns fuel into smoke and heat.
- **Validation refuses values that would be ignored**: `rate` on a `replace` source, `density` on an `add` source, `fuel` without `fire.reactionSpeed > 0`, and `flameSmoke` or `flameHeat` without `reactionSpeed > 0`. Each would otherwise validate and then do nothing, the same silent failure the issue complains about.
- **Source order stays irrelevant**: `Build` and `BuildObject` create every object's node before building any object, so `newSmokeDomain` already finds sources listed after the domain, and `validateSmokeDomainRefs` runs after all object IDs are collected. The reported order bug does not reproduce on main; `TestSmokeDomainReplaceSourceMatchesFluid3D` lists the domain first to keep it that way.

## Alternatives considered

- **Reuse `rate` as the held density for `replace`**: one field fewer, but `rate` is per second and the held value is not, and `fluid3d.Source` keeps them apart; one name with two units would confuse round-tripping tools.
- **A separate combustion block beside `fire`**: keeps render and simulation apart, but needs a second `ignition`, and the two can drift so that flame renders where nothing burns.
- **Accept and ignore the inert combinations**, as `fluid3d` itself does: friendlier to editors that toggle `mode` while leaving values in place, but the editor does not edit sources, and a scene file that validates should behave as written.

## Consequences

- **Benefits**: a scene file can express a fuel fire and a held-strength emitter exactly as `fluid3d` runs them; Kiln can drop its rate calibration and cooling approximation.
- **Costs and known limits**: renderers still drive fire emission from temperature; the flame grid is not uploaded. The editor inspector does not edit the new fields.
- **Verification**: `pkg/scenemodel/smoke_domains_fire_test.go` compares a scene domain step by step against a `fluid3d` domain built with the same config (`TestSmokeDomainReplaceSourceMatchesFluid3D`, `TestSmokeDomainFuelSourceBurnsLikeFluid3D`); `pkg/sceneformat/smoke_domain_test.go` covers round-trip, merge and the new validation errors.
