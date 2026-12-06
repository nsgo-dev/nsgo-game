# Agent Note: Scene-authored 3D trigger areas

Status: implemented

## Problem

`physics3d` already supports gravity, damping, buoyancy, and fluid-drag area volumes on trigger bodies. Scene files could create trigger shapes but had no fields that reached `Body.Area`, so scene-authored force fields required imperative Go setup.

## Decision

`sceneformat.Trigger3DComponent` exposes flat scalar fields for every `physics3d.AreaSettings` value. Enum fields use the runtime names `none`, `combine`, `replace`, `add` and `none`, `linear`, `inverse`, `inverseSquare`. Non-negative constraints apply to distances, damping, density, and drag. `BuildPhysics` resolves those fields before adding each `trigger3d` body and transforms the local point-gravity centre with the same transform the trigger's shape offset uses: the world position and rotation and the absolute axis scales, with a zero axis counted as 1. A mirrored (negative) scale therefore does not move the centre away from a shape offset that has the same local coordinates. `gravityUnitDistance` is local too and is multiplied by the largest absolute axis scale, so a scaled trigger keeps its falloff in proportion to its centre offset and shape. A trigger without `pointGravity` keeps a zero `GravityPoint`, so its `AreaSettings` and the `World3D` checksum stay identical to a trigger without area fields.

Flat fields preserve the existing component schema and editor representation, which has no vector field kind. The zero defaults produce an inactive area and preserve existing scenes.

## Alternatives considered

An embedded nested `area` mapping would mirror `AreaSettings` more closely, but it would require a new schema value kind and custom editor handling. Reusing the existing flat component fields keeps validation, canonical YAML, and inspector support consistent with other physics components.

## Consequences

Scene-authored trigger areas now participate in deterministic `World3D` gravity, damping, and fluid resolution as soon as `BuildPhysics` adds the trigger. Point-gravity centres follow parent translation, rotation, and scale. Existing `body3d` and `collider3d` trigger paths remain unchanged, so their schemas do not gain area fields.

Tests cover field validation, the complete field mapping, point gravity probed with `World3D.GravityAt` under a translated, rotated, and scaled parent, inverted gravity over 60 steps with bit-identical repeats, area damping matching body damping exactly, buoyancy settling at the density ratio, priority ordering independent of scene order, and an unchanged checksum for inactive area fields.
