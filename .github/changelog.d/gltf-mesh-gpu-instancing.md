### Added

- `gltf`, `scenemodel`: `EXT_mesh_gpu_instancing` nodes load into `Node.Instances` and `Drawable.Instances`, draw in one call per primitive with per-instance `_COLOR`, pick at every instance, and survive `ExportGLB`; files that require the extension load (#4078).
