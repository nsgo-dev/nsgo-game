# Agent Note: clearcoat material resource fields

Status: implemented

## Problem

The material resource needed stable YAML and scene hot-reload fields for clearcoat strength and roughness before renderer integration (#3223). An earlier draft of the change dropped the existing `transmission` and `ior` fields while adding clearcoat, and the scene-local material merge (`pkg/sceneformat/local_material.go`) had never compared or merged `Transmission` and `IOR`, so a local copy ignored file edits to them on hot reload.

## Decision

The material resource carries clearcoat strength and roughness as validated unit scalars next to the existing `transmission` and `ior` fields. A material with a custom shader rejects all four factors like the other built-in PBR fields. `syncLocalMaterial` and `materialsEqual` handle clearcoat, clearcoat roughness, transmission and IOR, so a scene-local copy follows edits to any of them unless the object changed that field itself. Renderer uniform and shader integration remains a separate follow-up so this format change does not alter the shared PBR layout.

## Alternatives considered

- Add renderer uniform integration in the same change. This would couple the resource contract to a shared GPU layout before the renderer work is ready, so it was deferred.
- Replace `transmission` and `ior` with the clearcoat fields. This would break existing material files and the exported API, so the fields stay.

## Consequences

Authors can round-trip clearcoat values through material YAML and scene material overrides, and the docs say the renderer does not draw them yet. The renderer still needs a later integration change to consume the fields, so #3223 stays open.
