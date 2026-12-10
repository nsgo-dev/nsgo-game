### Added

- `game/sceneformat`: a `body3d` object without a `collider3d` takes its shape from its glTF model's collider nodes, so a model's `-convcolonly` convex decomposition falls and collides as one compound body; `body3d.modelColliders: false` keeps the default box, and `collider3d.shapes` lists box, sphere, capsule, cylinder and convex shapes (a convex one optionally hulling a single model `node`) as a hand-written compound (#3867).
- `game/physics3d`: `BuildGLTFBodyShape` gathers glTF collider nodes onto one body as a compound shape, and `GLTFColliderOptions.MaxHullVertices` caps convex nodes' hulls (#3867).

### Changed

- `game/physics3d`: `BuildGLTFColliders` builds `-convcol` / `-convcolonly` nodes as static `ConvexHull` bodies instead of triangle meshes (#3867).

### Fixed

- `game/scenemodel`: `Build` no longer draws a model's collision-only nodes (`-colonly`, `-convcolonly` and the other `*colonly` suffixes, or `extras.collider.draw: false`); their scene3d nodes are still made (#3867).
