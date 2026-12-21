### Added

- `pkg/physics3d`: added deterministic volumetric approximate 3D convex decomposition (`DecomposeMesh`, `CompoundFromMesh`, `DecomposeOptions`) and analytical `ShapeTaperedCapsule` / `ShapeTaperedCylinder` (covering exact cones via `VerticalCone` or zero end radius) with GJK/EPA contacts, exact bounds, raycasts, GJK conservative-advancement `ShapeCast` support, volume/centroid/inertia integration, fluid buoyancy, `Save`/`Restore` JSON round-trips, checksums, and wireframe edges (#4375).
- `pkg/physics3d/physics3dgltf`: added `BodyShapeOptions.DecomposeConcave` and `BodyShapeOptions.DecomposeOptions` to automatically decompose concave glTF triangle-mesh collider nodes into compound convex hulls (#4375).
- `pkg/sceneformat`: added `"taperedCapsule"`, `"taperedCylinder"`, and `"cone"` shapes (with `topRadius`) plus `decompose`, `maxHulls`, `concavity`, and `resolution` fields to `collider3d`, `collider3d.shapes`, and `trigger3d` components and scene component schemas (#4375).
