### Added

- `pkg/sound`, `pkg/sound/acoustics3d`, `pkg/sceneformat`, `pkg/resource`: 3D acoustic propagation with `AcousticOccluder` and `acoustics3d.NewPhysics3DOccluder`, time-smoothed per-voice occlusion and wet-preserving obstruction with multi-ray soft-edge sampling and raycast budgeting, `AcousticPortal` shortest-path doorway routing, lock-free zero-allocation `EarlyReflectionBank` / `EarlyReflections` taps, and schema-validated YAML fields in `SoundSpatial`, `SoundZoneDoc`, `SoundPortalDoc`, `AcousticMaterialDoc`, and `SoundScene3D` (#4424).
