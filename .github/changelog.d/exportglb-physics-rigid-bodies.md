### Added

- `scenemodel`: `ExportOptions.Physics` writes `KHR_physics_rigid_bodies` and `KHR_implicit_shapes` for `body3d`, `collider3d`, `trigger3d`, and `joint3d` components in `ExportGLB`, recording unsupported physics features in `Report.Skipped` while leaving default output unchanged (#4911).
