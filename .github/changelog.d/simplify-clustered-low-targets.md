### Fixed

- `game/render3d`: `SimplifyMesh` and `SimplifySkinnedMesh` keep the shape of smooth meshes of 16,384 triangles or more at low targets instead of cutting off details and leaving fans of slivers (#5246).
