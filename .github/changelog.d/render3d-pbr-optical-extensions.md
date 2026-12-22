### Added

- `game/render3d`, `game/scenemodel`: add real-time physical PBR optical extensions (`VolumeFeature` for `KHR_materials_volume` Beer-Lambert attenuation and screen-space IOR refraction, `SpecularFeature` for `KHR_materials_specular`, `IridescenceFeature` for Belcour & Barla `KHR_materials_iridescence` thin-film interference, and `DispersionFeature` for `KHR_materials_dispersion`) with opt-in GPU pipelines, CPU reference evaluators, and `scenemodel` transmissive volume wiring (#4266).
