### Added

- `render3d/lightbake`: fog volumes and smoke domains traced as participating media, with multiple scattering, volumetric shadows and firelight on the surfaces around (`CameraRenderOptions.Volumes`) (#4611).
- `render3d`: `FogVolume.Medium` gives a fog volume's extinction and fire at any point, for renderers that trace light through it (#4611).
- `scenemodel`: `SmokeDomain.MediumVolume` returns a smoke domain as a fog volume without precomputed light transmittance (#4611).
