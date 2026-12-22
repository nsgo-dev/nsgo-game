# Agent Note: Hardware RayQuery GPU lightmap/camera baking and Delaunay tetrahedral light probe volumes

Status: implemented

## Problem

Offline baking and dynamic-object probe GI across `pkg/render3d`, `pkg/render3d/lightbake`, and `pkg/scenemodel` had two structural gaps (#4401):

1. `lightbake.Bake` and `BakeLightProbeGrid` executed exclusively on the CPU, and `RenderCamera`'s `Hardware` option traversed a flat BVH buffer inside a fragment shader with RGBA8 target packing instead of using NSGo v0.7.0's native `gpu.RayQuery` (`BLAS`/`TLAS` + WGSL `enable wgpu_ray_query;` compute shaders).
2. Runtime diffuse GI for dynamic objects relied on uniform axis-aligned `LightProbeGrid` lattices or unpartitioned inverse-distance-weighted `LightProbeVolume.Probes`, wasting probes in open air, placing probes inside solid geometry, and leaking light across thin separating walls.

## Decision

- **Unified `gpu.RayQuery` BLAS/TLAS scene builder and compute shaders (`pkg/render3d/lightbake/rayquery.go`)**:
  - `Options` and `CameraRenderOptions` accept `GPUDevice *gpu.Device` and a comparable `GPUWaiter` interface (implemented by `*gpu.SoftwareRenderer`, `*gpu.HardwareRenderer`, and `*gpu.Device`), plus `Options.Hardware` and `CameraRenderOptions.HardwareRayQuery` opt-in so existing fragment-shader `Hardware` callers and comparable-struct tests remain unchanged.
  - World-space scene triangles are partitioned into BLAS buckets by `(doubleSided, opaque, visibilityMask)` with `CustomIndex` equal to the contiguous GPU triangle offset, enabling O(1) `tris[h.instance_custom_data + h.primitive_index]` indexing, native single-sided vs double-sided culling (`RAY_FLAG_CULL_BACK_FACING` + `AccelInstanceTriangleCullDisable`), primary vs shadow visibility via 8-bit `TLASInstance.Mask`, and `AlphaMask` cutout evaluation inside `while (rayQueryProceed(&q))` using pre-UV-transformed coordinates and packed alpha tables.
  - Four portable WGSL compute shaders (`rqLightmapWGSL`, `rqProbeSHWGSL`, `rqProbeValidityWGSL`, `rqCameraBatchWGSL`) bind 7 read/write storage buffers (`<= 8` limit, zero storage textures, zero read/write aliasing, 2D workgroup dispatch within `MaxComputeWorkgroupsPerDim`, no `exp`/`log`/`fract`), release every temporary BLAS/TLAS/buffer/layout/pipeline before returning (zero leaks in `render3d.Resources()`), and transparently fall back to the exact CPU path when `dev == nil`, `!dev.SupportsRayQuery()`, `!dev.SupportsCompute()`, or the scene uses CPU-only textured albedo/projector cookies.
- **Pure-Go 3D Bowyer-Watson Delaunay `TetrahedralProbeVolume` (`pkg/render3d/tetra_probes.go`)**:
  - Uniformly normalizes deduplicated finite probes into `[-0.5, 0.5]^3` (preserving Euclidean spheres across elongated aspect ratios), detects `< 4`/collinear/coplanar clouds and degrades cleanly to 2D triangulation or segment/point interpolation without zero-volume tetrahedra, and runs float64 `orient3d` / `inSphere` Bowyer-Watson insertion with cavity star-shapedness repair so cospherical regular lattices and irregular doorway+outdoor clouds both produce strictly positive-volume manifold tetrahedralizations with symmetric `Neighbors[4]`.
  - Spatial grid seeding (`<= 32^3` cells with 6-neighbor BFS fill) seeds O(1) directed tetrahedral walks inside the convex hull; outside the hull, exact closest-point projection onto the convex-hull boundary triangles yields a 1-Lipschitz C0-continuous mapping everywhere in 3D.
  - `SampleSHWithNormal` / `SampleIrradiance` combine barycentric weights with per-probe `Validity` and smooth hemisphere + baked wall-avoidance `Normal` gating to eliminate light leaks across thin walls while keeping unweighted `SampleSH` C0-continuous across every shared face.
  - Deterministic versioned YAML persistence (`TetrahedralProbeVolumeDoc`, `SaveYAML`, `LoadTetrahedralProbeVolumeYAML`, `LoadTetrahedralProbeVolumeFS`, and `MarshalYAML`/`UnmarshalYAML`) enforces `KnownFields(true)`, strict index/orientation/finite validation, and lossless byte-identical round-trips while reusing `LightProbeGridVersion` (1) without touching `pkg/sceneformat`.
- **Wall-backface validity and virtual-offset baking (`pkg/render3d/lightbake/tetra_probes.go`) and runtime bridge (`pkg/scenemodel/tetra_probes.go`)**:
  - `BakeTetrahedralProbes` casts unculled Fibonacci sphere rays (via `rqProbeValidityWGSL` on GPU or `intersectDoubleSidedClosest` on CPU) to measure single-sided backface hit fractions, tests virtual-offset escape candidates within `MaxVirtualOffset` to move embedded/grazing probes into open space while keeping authored mesh vertices fixed, marks unrecoverable embedded probes `Invalid` (`Validity = 0`), records nearby outward wall normals, and path-traces L2 SH9 at each probe's relocated position.
  - `scenemodel.TetrahedralProbeSet`, `SampleDynamicObjectLightProbes`, and `UpdateProbeIBLForDynamicObject` select the highest-priority containing (or nearest exterior) tetrahedral probe volume for dynamic objects and fall back to `Built.SampleLightProbes`.

## Alternatives considered

- **Route `CameraRenderOptions.Hardware` to `RayQuery` automatically without `HardwareRayQuery`**: Would enable `RayQuery` with zero option changes, but breaks existing `TestCameraGPULighting` readback/shading assertions that specifically verify the fragment-shader `HardwareShading` pass. Rejected in favor of explicit `GPUDevice` or `HardwareRayQuery: true`.
- **Store `GPUWait func()` directly on `Options` and `CameraRenderOptions`**: Slightly fewer types, but makes `CameraRenderOptions` uncomparable and breaks existing equality assertions in `camera_internal_test.go`. Rejected in favor of the comparable `GPUWaiter` interface already satisfied by `*gpu.SoftwareRenderer`, `*gpu.HardwareRenderer`, and `*gpu.Device`.
- **Perturb input coordinates to break cospherical degeneracies in Bowyer-Watson**: Simplifies `inSphere` tie-breaking, but can create thin zero-volume boundary slivers on flat faces of regular lattices that must be peeled afterwards. Rejected in favor of exact unperturbed float64 predicates with strict cavity star-shapedness enforcement.

## Consequences

- **Benefits**: Hardware and software `gpu.RayQuery` accelerate lightmap baking, regular/tetrahedral probe baking, and camera path tracing with zero leaked GPU resources and bit-identical CPU fallback when unsupported; irregular Delaunay probe clouds deliver O(1) C0-continuous L2 SH interpolation, automatic virtual-offset wall avoidance, and leak-free lighting across thin walls.
- **Costs and limits**: Scenes with textured diffuse/emissive maps or spot projector cookies still run lightmap/probe baking on the CPU path (only `AlphaMask` cutouts are evaluated inside the lightmap/probe WGSL kernel); `TetrahedralProbeVolume` YAML files are loaded via `render3d` / `scenemodel.TetrahedralProbeSet` helpers rather than `sceneformat.ObjectDoc` until scene-schema integration is added separately.
