### Added

- `render3d/lightbake`: opt-in colored transmissive shadow rays (`CameraRenderOptions.TransmissiveShadows`, with dielectric Fresnel `1 - F`, base-color/transmission-map tinting and Beer-Lambert volume absorption via `Material.AttenuationDistance` and `Material.AttenuationColor`) and deterministic punctual-light caustic photon mapping (`CameraRenderOptions.Caustics`, `CausticsOptions`) for point, spot and directional lights through specular refractive and reflective surfaces (#4451).

### Fixed

- `render3d/lightbake`: `punctualLight` now converts spot light `InnerConeAngle` and `OuterConeAngle` through `render3d.SpotLight.ConeScaleOffset` before calling `render3d.SpotConeAttenuation`, and `dielectricF0`/`effectiveIOR` sanitize non-finite `IOR` values (#4451).
