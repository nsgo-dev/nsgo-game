### Added

- `game/pkg/scene3d`: `GPUDecalRenderer.UploadNormalMapRGBA` binds a tangent-space normal map to a `TextureID`, and `WriteLights` gives normal-mapped decals an ambient radiance and up to `MaxDecalLights` `DecalLight`s; a relief pass then multiplies the receiver's color by how much the map changes its diffuse light, weighted by the decal's alpha. `DecalVertex.Tangent` carries the decal's local +X for the tangent frame, and `RemoveNormalMap` unbinds a map. A renderer without normal maps draws exactly as before (#3702).
- `game/pkg/scenemodel`: `Renderer` samples a decal's `normal` map in `ShadingLit`, so lit receivers show its relief in the frame's lights, blended by the decal's alpha; decals without one render unchanged (#3702).
