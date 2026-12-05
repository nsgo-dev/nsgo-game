### Added

- `pkg/scenemodel`, `pkg/render3d`: `render3d.MaxShadowedSpotLights`, `scenemodel.Built.ShadowedSpotLights` and `scenemodel.Built.ShadowedSpotLightCount` select, in document order, the visible spot lights with `shadows: true` that a four-tile spot shadow atlas can hold, each with its object ID and `shadow` settings, and count the ones beyond that capacity (#3232).
