# Agent Note: Scene-authored 3D trigger areas

Status: implemented

## Problem

`physics3d` already supports gravity, damping, buoyancy, and fluid-drag area volumes on trigger bodies. Scene files could create trigger shapes but had no fields that reached `Body.Area`, so scene-authored force fields required imperative Go setup.

## Decision

`sceneformat.Trigger3DComponent` exposes flat scalar fields for every `physics3d.AreaSettings` value. Enum fields use the runtime names `none`, `combine`, `replace`, `add` and `none`, `linear`, `inverse`, `inverseSquare`. Non-negative constraints apply to distances, damping, density, and drag. `BuildPhysics` resolves those fields before adding each `trigger3d` body and transforms the local point-gravity centre through the object's composed world transform.

Flat fields preserve the existing component schema and editor representation, which has no vector field kind. The zero defaults produce an inactive area and preserve existing scenes.

## Alternatives considered

An embedded nested `area` mapping would mirror `AreaSettings` more closely, but it would require a new schema value kind and custom editor handling. Reusing the existing flat component fields keeps validation, canonical YAML, and inspector support consistent with other physics components.

## Consequences

Scene-authored trigger areas now participate in deterministic `World3D` gravity, damping, and fluid resolution as soon as `BuildPhysics` adds the trigger. Point-gravity centres follow parent translation, rotation, and scale. Existing `body3d` and `collider3d` trigger paths remain unchanged, so their schemas do not gain area fields.

Tests cover field validation and the complete mapping of gravity, point gravity, damping, and fluid settings.
