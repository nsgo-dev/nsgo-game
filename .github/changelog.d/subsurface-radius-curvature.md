### Changed

- `scenemodel`, `render3d/lightbake`: a solid `subsurface` wraps light past the terminator by its `radius` times the surface curvature, from screen-space derivatives in the feature shader and from the vertex normals in `RenderCamera`, so flat surfaces no longer wrap and tightly curved ones wrap fully; `render3d.SubsurfaceWrap` gives the width (#3903).
