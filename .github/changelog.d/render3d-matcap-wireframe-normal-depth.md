### Added

- `pkg/render3d`: add `MatcapMaterial`, `MatcapPipeline`, and CPU reference helpers (`EvaluateMatcapUV`, `PerturbMatcapNormal`, `ShadeMatcapCPU`) for view-space spherical MatCap shading with optional tangent-space normal maps, tint/opacity, double-sided normal flipping, and single-gamma sRGB target output (#4267).
- `pkg/render3d`: add portable barycentric wireframe rendering (`BuildWireframeMesh`, `UploadWireframeMesh`, `WireframeMaterial`, `WireframePipeline`) working identically across WebGPU, Metal, Vulkan, D3D12, GLES3, and `gpu.NewSoftwareRenderer` without hardware `PolygonModeLine` (#4267).
- `pkg/scenemodel`: add per-material `MaterialShadingMatcap`, `MaterialShadingNormal`, `MaterialShadingDepth`, and `Wireframe` overrides on `scenemodel.Material` so individual parts render independently inside lit and HDR/bloom scenes (#4267).
