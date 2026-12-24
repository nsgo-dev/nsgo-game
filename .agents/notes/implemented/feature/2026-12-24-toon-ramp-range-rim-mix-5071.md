# Agent Note: full-range toon ramps and lit rims in material files

Status: implemented

## Problem

A toon ramp was read at `clamp(N·L, 0, 1)`, so every surface facing away from the light took its left end and artists could not shade that side. The rim's lighting mix existed only for MToon parts, not in material files (#5071).

## Decision

1. **`toon.rampRange` is an enum, `lit` or `full`**, rather than a flag, so another mapping can be added. `full` reads the ramp at `N·L * 0.5 + 0.5`. The default stays `lit`, so existing materials draw as before.
2. **A cast shadow still moves the lookup to the ramp's left end** under both ranges.
3. **`toon.rimLightingMix` reuses MToon's factor** and applies to the cel rim too, instead of a second setting for the same idea.
4. The shader receives the range through the value that already said a ramp is present (1, or 2 for a full range), so the uniform layout is unchanged.
5. `rimFresnelPower` and `rimLift` stay out of material files: they shape MToon's parametric rim, which the file format does not draw.

## Alternatives considered

- **Making `full` the default**: it matches more tools, but changes how every existing ramp material looks.
- **A boolean field**: it leaves no room for a third mapping without another field that contradicts it.

## Consequences

- **Benefits**: half-Lambert ramps from other tools can be used unchanged.
- **Costs**: a ramp made for one range looks wrong under the other, and nothing in the image says which it was made for.
- **Verification**: `pkg/scenemodel/material_layers_test.go` and `toon_rim_ramp_internal_test.go`.
