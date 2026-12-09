### Added

- `game/pkg/scenemodel`: `ShadowMapInfo` reports `AtlasWidth`, `AtlasHeight` and, for a cascaded directional map, each cascade's view depths and texel size in `Cascades` (`ShadowCascadeInfo`) (#3672).

### Fixed

- `game/pkg/scenemodel`: `Renderer` reads a directional light's `shadow.cascades`, shadowing it with a `render3d.CascadedShadowMap` split over the camera's view out to `shadow.maxDistance`, so shadows near the camera are sharper than one map covering the same distance; `ShadowInfo` and `RenderStats.TextureBytes` report the cascade atlas (#3672).
