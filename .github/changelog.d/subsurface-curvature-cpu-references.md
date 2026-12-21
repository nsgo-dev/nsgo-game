### Changed

- `render3d`: `ShadePoint` and `ShadeClusteredPoint` wrap a solid subsurface by the new `PBRMaterial.Curvature`, where zero is a flat surface that does not wrap and `UnknownCurvature` keeps the old fixed half wrap (#4074).
