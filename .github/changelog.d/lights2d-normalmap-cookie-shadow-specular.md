### Added

- `pkg/lights2d`: normal-mapped sprites take a specular map and shininess for a Blinn-Phong highlight through `NormalSprite.SpecularMap` and `Shininess`, `ShadeNormalMapSpecular` and `Scene.ShadeNormalMapSpecular`, on both the GPU shader and the CPU path (#4158).

### Fixed

- `pkg/lights2d`: normal-mapped sprites follow a light's `Texture` cookie (with `TextureScale`, `TextureOffset` and `ConeAngle`) and tint occluded pixels with `Light.ShadowColor` and `DirectionalLight.ShadowColor`, as the light buffer does, on both the GPU shader and the CPU path (#4158).
