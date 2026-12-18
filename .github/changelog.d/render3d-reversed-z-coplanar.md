### Added

- `math3d`, `scene3d`: reversed-Z depth projections (`PerspectiveReversedZO`, `Projection.ReversedZ`) (#4022).
- `gltf`: `Material.DepthLayer` reads the optional `extras.depthLayer` coplanar layering offset (#4022).
- `render3d`: reversed-Z pipelines and post-processing, and `ResolveStaticCoplanarConflicts` (#4022).

### Changed

- `render3d`: the built-in WGSL shaders handle reversed-Z, and `StaticMegaBatchOptions` is no longer comparable (#4022).
