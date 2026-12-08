### Added

- `pkg/sceneformat`, `pkg/world3d/csg`, `pkg/scenemodel`: root CSG objects accept `shading` (`auto`, `flat`, `smooth`) and `smoothAngle` (`(0, 180]`, default `30`), with `Result.Shade`, CSG cache and lightmap hash invalidation, and field-path validation rejecting non-root use (#3196).
- `pkg/render3d`: `Mesh.GenerateNormals` honors the crease `angle` threshold in radians with position welding and crease splitting, and unshares triangle corners for flat shading (#3196).
