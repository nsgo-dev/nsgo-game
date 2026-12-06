# Agent Note: Import glTF punctual lights into scene models

Status: implemented

## Problem

glTF assets can carry `KHR_lights_punctual` lights (Blender's exporter writes its lamps this way), but the loader discarded the root light definitions and node references, and refused files that list the extension as required. A scene that drew a lit model had to declare every lamp again as a separate `light:` object, and those copies did not follow the model's object.

## Decision

`pkg/gltf` parses `KHR_lights_punctual` into `Document.Lights` and `Node.Light` with the spec defaults (white, intensity 1, unbounded range, spot cones 0 and pi/4), validates types, ranges, cone angles and node indices with JSON paths, and accepts the extension in `extensionsRequired`.

Scene files opt in per object with `modelLights` (version 4), and `modelLightIntensity` multiplies the imported intensities. glTF intensities are photometric (candela, lux) while `LightDoc.Intensity` is a unitless scale, and exporters differ, so the multiplier is how a scene adapts a model's lights. Both fields require `model`; that check runs in `checkModelRefs`, on whole objects only, so an instance override that only turns lights on (`overrides: {lamp: {modelLights: true}}`) is valid. Override fields are version-gated in `validateOverrides` like the other version 4 override fields, and the JSON schemas list both fields in `scene.v4.json` only.

`scenemodel` appends one `Light` per lit glTF node it builds, on that node, so the light follows the object; `modelNode` limits lights to that subtree and `modelMesh` yields none, because no glTF nodes are built. Shadows stay off, since glTF has no field for them. `Light.ModelNode` names the source glTF node. An object can then own several entries of `Built.Lights` (its own `light:` and its model's lights), so code that looks up an object's light by object ID, the cutscene's light tracks and the editor's live light sync, skips entries with a `ModelNode`; otherwise a model light would stand in for the object's own light and receive its animated or edited values.

`LightDoc.Color` is an 8-bit sRGB CSS string and the renderer parses it into `core.Color`, which holds 8 bits per channel. A glTF color is linear and may exceed 1, so the brightest channel above 1 is divided out of the color and multiplied into the intensity instead of being clamped.

## Alternatives considered

- Enabling model lights for every model: no extra field, but it changes the look of existing scenes whose models carry lamps the scene already re-declared by hand. Import stays opt-in.
- Carrying a linear `[3]float32` color on `scenemodel.Light` that the renderer prefers over `Doc.Color`: exact color, but every light path (`SceneLights`, `LightRig`, `LightRigNear`, the shadow setup) would read two sources. Folding the HDR part into the intensity keeps the existing light pipeline and only loses the 8-bit quantization the scene-file lights already have.
- Checking `modelLights requires model` in `validateModel`: simpler, but `validateOverrides` validates a probe object built from the override alone, so a lights-only override on an instance would be refused.

## Consequences

Existing scenes keep their lighting. Opted-in models gain directional, point and spot lights that follow model node transforms, and a software render of a model's lights matches the same lights declared by hand as `light:` objects (`TestModelLightsRenderLikeDeclaredLights`). Model light colors are quantized to 8-bit sRGB like scene-file light colors.
