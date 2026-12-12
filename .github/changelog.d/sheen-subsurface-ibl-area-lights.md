### Added

- `render3d`, `scenemodel`: sheen and subsurface shade probe image-based light, a thin subsurface gathering the light behind it, and area lights, through `ProbeIBLLobesWGSL` (CPU reference `EvaluateProbeIBLLobes`) and the clustered `_lobes` shading functions (#3903).

### Fixed

- `render3d`: `ShadeClusteredPoint` adds the subsurface term of point and spot lights, which the clustered feature shaders already drew (#3903).
