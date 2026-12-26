### Fixed

- `pkg/render3d`: `SimplifyMesh` and `SimplifySkinnedMesh` collapse the corners of hard-edged parts and UV charts and dissolve the sides of open bands, so meshes of small boxes, rivets and bands reach their ratio instead of losing their smooth parts first (#5193).
