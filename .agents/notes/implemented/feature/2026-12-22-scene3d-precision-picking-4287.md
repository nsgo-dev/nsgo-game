# Agent Note: Precision 3D CPU picking and collision-free GPU ID-buffer picking

Status: implemented

## Problem

3D picking in `pkg/scene3d` and `pkg/scenemodel` lacked precision, performance, and coverage needed for texture painting, decals, instanced props, morphed rigs, CAD lines/points, and GPU-displaced geometry (issue #4287):

- `scene3d.RayHit` carried no barycentric coordinates, UV0, instance index, or element index, and `MeshCollider.IntersectRay` discarded `(u, v)` from Möller–Trumbore while scanning every triangle linearly (`O(T)`) with no `CullBackfaces` option and float32 `NormalMatrix` underflow risk at small scales.
- No `InstancedCollider`, `LineCollider`, or `PointCloudCollider` existed, and `scenemodel.Drawable.SetMorphWeights` never refreshed `Node.LocalBounds` or an attached `*scene3d.MeshCollider` for unskinned morph-target drawables.
- `scenemodel.ShadingObjectID` wrote a lossy 24-bit FNV hash of `object.ID` without part or instance granularity or a small-region GPU pick/readback path for alpha-masked and vertex-displaced geometry.

## Decision

1. **Preserve `scene3d.Collider` compatibility via optional `DetailedCollider`.** `RayHit` gains `Barycentric`, `HasBarycentric`, `UV`, `HasUV`, `InstanceID` (`-1` on every non-instanced path), and `ElementIndex`. Existing `Collider` implementations keep compiling while `MeshCollider`, `SphereCollider`, `InstancedCollider`, `LineCollider`, and `PointCloudCollider` implement `DetailedCollider.IntersectRayDetail`.
2. **Accelerate local narrow-phase picking with immutable read-only SAH BVHs (`pkg/scene3d/pick_bvh.go`).**
   - `MeshCollider`, `InstancedCollider`, `LineCollider`, and `PointCloudCollider` lazily build compact 40-byte-node binned SAH BVHs under a `sync.RWMutex` and traverse them read-only on a fixed stack with near-to-far ordering and dynamic `bestT` pruning.
   - `rayAABBSlab` handles `dir == 0` explicitly per axis (NaN-safe) with a small ULP margin on the far slab so flat axis-aligned quads and exact AABB boundaries never false-miss; `rayAABBExpandedSlab` projects local boxes onto the world ray (`M_3x3^T * worldRay.Dir`) and prunes with `bestT + tieEps` for zero false negatives under non-uniform scale or shear. `LineCollider`, `PointCloudCollider`, and `InstancedCollider` implement optional `WorldBoundsCollider` (consulted by `Node.WorldBounds()`) so broad-phase bounds always enclose world-space thresholds and scaled point radii.
   - `transformNormalMat4` normalizes the 3×3 matrix by maximum element magnitude in `float64` and scales cofactors by `sign(det)` before normalizing, preserving the `det < 0` outward-normal sign while avoiding both tiny-scale (`0.001`) and anisotropic (`1000, 0.001, 0.001`) underflow. `MeshCollider.CullBackfaces` checks `det_MT_local > tol`, matching outward normals and glTF/renderer mirrored winding (`det < 0`).
3. **Sync unskinned morph colliders via `MeshCollider.SetTriangles`.** `Drawable.SetMorphWeights` and `Drawable.SetMorphTargets` call `syncMorphColliderAndBounds()` (implemented in `pkg/scenemodel/pick.go`) for unskinned drawables, evaluating live morphed vertices with `evalMorphMeshCPU` (or restoring base `p.Mesh.Positions` when targets are cleared), replacing the collider's slice through `mc.SetTriangles`, and updating `Node.LocalBounds`. `AttachMeshColliders` populates UV0 when all parts carry UVs and gives morphed drawables exclusive colliders.
4. **Build `scenemodel.GPUPicker` with monotonic 32-bit RGBA8 IDs and sub-frustum cropping (`pkg/scenemodel/pick_gpu.go`).**
   - Assigns contiguous monotonic ID ranges (`1..MaxUint32`, tracked in `uint64` to prevent wraparound, `0` = miss) per `(drawable, part, instance)` resolved in `O(log R)` via overflow-safe binary search (`target - baseID >= count`).
   - Non-instanced draws pack `u_pick.id_info.x` directly in the fragment shader; instanced draws pack `u_pick.id_info.x + @builtin(instance_index)` into a `@interpolate(flat) vec4<f32>` varying with exact rounding in `fs_pick_instanced`. Alpha-mask sampling preserves explicit `AlphaCutoff == 0` and `BaseColor.W == 0` and caches `*render3d.GPUSampler` instances matching `Texture.Sampler`.
   - Follows NSGo v0.7.0 GPU resource rules: child `*core.Scope` (`baseScope`, holding the close cleanup) and all `dev.Create*`/`render3d.*` allocations run inside `Scope.Run`, pipelines pre-resolve before `BeginRenderPass`, per-draw uniforms use a plain dynamic-offset `*gpu.Buffer` aligned to `max(256, MinUniformBufferAlignment)`, replaced/transient GPU objects are retired until `BeginFrame`/`Close` (or post-synchronous readback when idle), and `EncodePickRect` never calls `dev.Submit`.

## Alternatives considered

- **Break `scene3d.Collider.IntersectRay` to return `ColliderHit` directly:** Strongest argument is a single method without an extra interface. Rejected because `Collider` is a public interface and changing its signature would break external implementations.
- **Pass `@interpolate(flat) id: u32` from vertex to fragment shader in `GPUPicker`:** Strongest argument is zero float conversion before fragment output. Rejected because packing the 4 constant UNORM8 channels per instance in the vertex shader produces bit-exact 8-bit outputs across WebGPU, Metal, Vulkan, D3D11, WebGL 2, GLES 3.0, and `gpu.SoftwareRenderer` without integer-varying backend quirks.
- **Render full-resolution ID buffer and read back a 1×1 region:** Strongest argument is reusing a single frame ID buffer across multiple picks in one frame. Rejected because full-resolution rasterization wastes fill rate and VRAM on every pick when typical pointer picks only query a 1×1 pixel or small marquee rect; callers needing batching can use `PickRect` or `EncodePickRect`.

## Consequences

- **Benefits:** Large meshes (>10k triangles) and instanced/line/point scenes pick in logarithmic time with exact barycentrics, UV0, and element/instance IDs; unskinned morphed meshes pick at their live pose; GPU ID picking resolves exact `(Drawable, Part, InstanceID)` without collisions across instanced, alpha-masked, morphed/skinned, and custom WGSL vertex-displaced geometry with zero resource leaks.
- **Costs:** `MeshCollider` stores an extra mutex and lazy BVH per distinct collider when triangle counts reach `pickBVHBuildMin` (8 triangles); `GPUPicker` compiles one shader/pipeline per unique `(instanced, reversedZ, cullMode, frontFace, displaceWGSL)` combination until `Close()`.
