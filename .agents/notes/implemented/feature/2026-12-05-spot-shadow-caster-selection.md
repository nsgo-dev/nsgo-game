# Agent Note: Spot shadow caster selection

Status: implemented

## Problem

Scene lights can request shadows, but local spot-light shadow support currently has one renderer slot. Tools need a deterministic way to identify the first shadow-capable spot lights while an atlas renderer is added incrementally.

## Decision

`render3d.MaxShadowedSpotLights` defines a four-light atlas capacity. `scenemodel.Built.ShadowedSpotLights` walks built lights in document order, filters to visible and enabled spot lights with `shadows: true`, converts them to render3d spot lights, and returns at most that capacity as `ShadowedSpotLight` values that also carry the light's object ID and a copy of its `shadow` settings. `Built.ShadowedSpotLightCount` applies the same filter without the cap, as the diagnostic #3232 asks for when more spots request shadows than the atlas holds.

## Alternatives considered

Selecting the nearest lights was considered because the existing light rig prioritizes camera-near local lights, but document order keeps atlas assignment stable when the camera moves and lets authored scenes choose priority explicitly. Returning every requested light was considered, but it would make callers allocate and define a second capacity policy. Returning plain `[]render3d.SpotLight`, as the issue's first sketch did, was rejected: `render3d.SpotLight` has no shadow fields, so the atlas renderer would lose each light's bias and normalBias (which `shadowLights` already keeps for slot 0) and could not map a tile back to its object, and adding them later would break the public signature.

## Consequences

Renderer follow-ups can assign stable atlas tiles without duplicating scene visibility or conversion rules. Lights beyond four remain available to ordinary lighting and are omitted from this selection API until atlas capacity is expanded.
