### Added

- `skeletal`: slot `deform` animation keyframes (`DeformKeyframe`) with linear, stepped, and cubic Bezier interpolation and crossfade blending, `Skeleton.Bounds`, `Skeleton.HitTest`, and `Skeleton.DeformedMesh` using deformed world-space mesh vertices (#1410).
- `editor`: rig viewport displays live deformed mesh triangle wireframes (and vertex markers for the selected mesh slot) (#1410).

### Fixed

- `skeletal`: weighted mesh attachments now apply bind-pose inverse bone skinning, preserve back-to-front draw order with rigid sprites, remap trimmed atlas frame UVs without bleeding, apply slot alpha and tint to `DrawVertices`, and allocate nothing in CPU skinning or `DeformMeshInto` (#1410).
