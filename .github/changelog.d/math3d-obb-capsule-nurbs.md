### Added

- `pkg/math3d`: add `OBB` (oriented bounding box with 15-axis SAT, ray intersection, `OBBFromAABB`, and `Transform`), `Capsule` (swept-sphere volume with exact segment-segment, segment-AABB, and cylinder-plus-hemisphere ray intersections), `NURBSCurve` (implementing `Curve3D` with rational Cox-de Boor evaluation and analytical derivatives), and `NURBSSurface` (tensor-product rational surface with `Point`, `TangentU`, `TangentV`, and pole-safe `Normal`) (#4318).
