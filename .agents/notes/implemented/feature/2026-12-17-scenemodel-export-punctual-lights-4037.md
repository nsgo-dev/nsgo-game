# Agent Note: Export scene lights as KHR_lights_punctual

Status: implemented

## Problem

`ExportGLB` wrote meshes, materials, skins, clips and cameras but recorded every scene light as skipped, so a lit scene arrived dark in an engine while the same scene exported from Blender arrived lit. The import direction already existed ([model lights](2026-12-05-gltf-model-lights.md)), and a caller could not add the lights after export because the scene-to-glTF node mapping is internal (#4037).

## Decision

`ExportOptions.Lights` writes each visible, enabled directional, point and spot light of `Built.Lights` as a `KHR_lights_punctual` light on the glTF node of its scene node, using the same required-node path as `ExportOptions.Cameras`: the node and its ancestors are exported even when nothing under them draws, and with `Flatten` the node becomes a root with its world transform. Both glTF and scene lights shine along local -Z, so the node's transform needs no correction. A skinned mesh node is written at the identity, so a light or camera on a skinned node is split off onto a node with the transform, as hierarchical export already did and now flattened export does too; before this, a flattened camera on a skinned object sat at the origin. The root extension and `extensionsUsed` entry appear only when a light is written, so a scene without lights exports byte-identical with or without the option.

Values map so the model-light import reads them back unchanged: color is the light's linear tint with its temperature applied (`lightLinearColor`), intensity and range carry over as they are, and cone angles convert from degrees to radians. The scene's intensity is unitless and the renderer defines no lux or candela equivalent, so no fixed conversion is correct; `ExportOptions.LightIntensityScale` (default 1) multiplies the written intensities, the export-side counterpart of `modelLightIntensity`, so a caller handing the file to an engine picks the factor for its scenes and a re-import with the inverse restores the values.

Area lights have no `KHR_lights_punctual` type and stay in `ExportReport.Skipped` with a reason that says so. glTF allows one light per node, so a second light on a node that already carries one is skipped as well. Shadows, fades, masks and projectors have no field in the extension and are dropped without a report entry, as the import drops them in the other direction.

## Alternatives considered

- **Writing lights by default**: the issue allowed it, and Kiln would not need to set an option. `Cameras` is opt-in and the documented promise is that unset options leave the output as it was, so lit scenes exported by existing callers keep their bytes; callers that want lights set one field.
- **A fixed conversion to candela and lux**: matches what the extension's units say, but any factor would be invented, since scene brightness has no physical unit, and the importer copies glTF intensity unscaled, so a converted value would not survive export and re-import without the caller knowing the factor anyway.
- **A separate light-only node under each light's node**: would keep a light off a node that already carries a camera, but glTF allows a camera and a light on one node, and an extra node changes the hierarchy importers see.

## Consequences

- **Benefits**: a lit scene exports with its directional, point and spot lights on nodes whose world transforms match the scene, and `modelLights` reads them back with the same kind, color, intensity, range and cone angles.
- **Costs**: a light's temperature is baked into its color, so re-import yields the tinted color without a temperature; shadow and fade settings are lost in the GLB.
- **Testing**: `TestExportGLBLights` exports directional, point, spot, area and hidden lights in hierarchical and flattened modes, checks node world matrices, the area-light skip, determinism and `extensionsUsed`, and re-imports with `modelLights`; `TestExportGLBLightsLeaveUnlitScenesUnchanged` checks byte identity for a scene without lights; `TestExportGLBLightIntensityScale` checks the scale and its inverse on re-import; `TestExportGLBLightOnSkinnedObject` checks the light node's world transform on a skinned object in both modes.
