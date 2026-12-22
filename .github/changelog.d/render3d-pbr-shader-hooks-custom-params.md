### Added

- `render3d`: add `ParamMat3`, `ParamMat4`, and feature-gated `ParamStorageBuffer` parameter kinds to `CustomMaterial` with std140 matrix packing, fallback storage buffers, and safe bind-group retirement (#4264).
- `render3d`: add structured `PBRShaderHooks` and `HookedPBRMaterial` (`Material.WithHooks`, `CompileCheckPBRHooks`) for vertex and surface WGSL hooks on built-in PBR materials with matching deformed/alpha-tested shadow caster helpers (#4264).
