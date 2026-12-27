### Changed

- `pkg/scenemodel`: share reference-counted immutable `GPUFullSkinnedMesh` buffers (base, LODs, and smoothed outlines) across skinned instances and defer unused per-part CPU-skinning vertex buffers until a runtime fallback needs them, extend `Built.DropUploadedData()` to free rigid LOD and instanced attributes and clear `Assets` primitive/skin caches in `forget()`, and precompute RGBA8 CPU mipmap chains off the UI thread inside `unpackAhead` (#5221).
