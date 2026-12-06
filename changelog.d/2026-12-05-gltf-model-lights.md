### Added

- `gltf`: parse `KHR_lights_punctual` lights into `Document.Lights` and `Node.Light`, and load files that require the extension (#3276).
- `scenemodel`: opt into a glTF model's `KHR_lights_punctual` lights with `modelLights` (scene version 4), scaled by `modelLightIntensity`; each light hangs on its glTF node and follows the object (#3276).
