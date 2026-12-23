### Changed

- `game/physics3d`, `game/physics3d/gpuxpbd`: constraint colouring no longer counts pinned particles as shared, so tethers to one pin solve in one batch in the parallel CPU solver (`SoftWorld.Workers >= 1`) and in `GPUSoftSim`; add `ColorDistanceConstraintsSkipPinned`, `ColorBendingConstraintsSkipPinned` and `ColorVolumeConstraintsSkipPinned` (#4994).
