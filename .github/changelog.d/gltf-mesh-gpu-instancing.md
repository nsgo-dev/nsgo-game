### Added

- `gltf`, `scenemodel`, `lightbake`: `EXT_mesh_gpu_instancing` nodes load into `Node.Instances` and `Drawable.Instances`, draw in one call per primitive with per-instance `_COLOR`, pick at every instance, show in `RenderCamera`, survive `ExportGLB`, and export one copy per instance to `ExportUSDZ`; files that require the extension load (#4078).
