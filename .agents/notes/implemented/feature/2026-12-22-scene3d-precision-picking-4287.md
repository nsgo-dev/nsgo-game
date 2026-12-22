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
   - `rayAABBSlab` handles `dir == 0` explicitly per axis with a small ULP margin on the far slab so flat axis-aligned quads and exact AABB boundaries never false-miss; `rayAABBExpandedSlab` expands boxes conservatively by `r0 + k*t` for line/point world and angular thresholds.
   - `transformNormalMat4` normalizes the 3×3 matrix by maximum element magnitude in `float64` before computing `cofactor / det`, preserving the `det < 0` outward-normal sign while avoiding `0.001`-scale underflow. `MeshCollider.CullBackfaces` checks `det_MT_local > tol`, matching outward normals and glTF/renderer mirrored winding (`det < 0`).
3. **Sync unskinned morph colliders via `MeshCollider.SetTriangles`.** `Drawable.SetMorphWeights` calls `syncMorphColliderAndBounds()` (implemented in `pkg/scenemodel/pick.go`) for unskinned morph drawables, evaluating live morphed vertices with `evalMorphMeshCPU`, replacing the collider's slice through `mc.SetTriangles` (avoiding shared-slice aliasing and concurrent races), and updating `Node.LocalBounds`. `AttachMeshColliders` populates UV0 when all parts carry UVs and gives morphed drawables exclusive colliders.
4. **Build `scenemodel.GPUPicker` with monotonic 32-bit RGBA8 IDs and sub-frustum cropping (`pkg/scenemodel/pick_gpu.go`).**
   - Assigns contiguous monotonic ID ranges (`1..N`, `0` = miss) per `(drawable, part, instance)` resolved in `O(log R)` via binary search, avoiding both hash collisions and O(instances) CPU table allocations.
   - Unpacks `u32` IDs (`base_id + @builtin(instance_index)`) to 4 linear `RGBA8Unorm` channels in the vertex shader (avoiding integer varying incompatibilities on WebGL 2 / GLES 3.0) and renders into an offscreen `RGBA8Unorm` + `Depth32Float` `render3d.RenderTexture` using a tight 1×1 or `W×H` clip-space remap matrix over `cam.ViewProj()` (supporting perspective, orthographic, forward-Z, reversed-Z, regions, and jitter).
   - Follows NSGo v0.7.0 GPU resource rules: child `*core.Scope` and all `dev.Create*`/`render3d.*` allocations run inside `Scope.Run`, per-draw uniforms use a plain dynamic-offset `*gpu.Buffer` aligned to `max(256, MinUniformBufferAlignment)` reset in `BeginFrame`, replaced GPU objects are retired until `BeginFrame`/`Close`, and `EncodePickRect` never calls `dev.Submit`.

## Alternatives considered

- **Break `scene3d.Collider.IntersectRay` to return `ColliderHit` directly:** Strongest argument is a single method without an extra interface. Rejected because `Collider` is a public interface and changing its signature would break external implementations.
- **Pass `@interpolate(flat) id: u32` from vertex to fragment shader in `GPUPicker`:** Strongest argument is zero float conversion before fragment output. Rejected because packing the 4 constant UNORM8 channels per instance in the vertex shader produces bit-exact 8-bit outputs across WebGPU, Metal, Vulkan, D3D11, WebGL 2, GLES 3.0, and `gpu.SoftwareRenderer` without integer-varying backend quirks.
- **Render full-resolution ID buffer and read back a 1×1 region:** Strongest argument is reusing a single frame ID buffer across multiple picks in one frame. Rejected because full-resolution rasterization wastes fill rate and VRAM on every pick when typical pointer picks only query a 1×1 pixel or small marquee rect; callers needing batching can use `PickRect` or `EncodePickRect`.

## Consequences

- **Benefits:** Large meshes (>10k triangles) and instanced/line/point scenes pick in logarithmic time with exact barycentrics, UV0, and element/instance IDs; unskinned morphed meshes pick at their live pose; GPU ID picking resolves exact `(Drawable, Part, InstanceID)` without collisions across instanced, alpha-masked, morphed/skinned, and custom WGSL vertex-displaced geometry with zero resource leaks.
- **Costs:** `MeshCollider` stores an extra mutex and lazy BVH per distinct collider when triangle counts reach `pickBVHBuildMin` (8 triangles); `GPUPicker` compiles one shader/pipeline per unique `(instanced, reversedZ, cullMode, frontFace, displaceWGSL)` combination until `Close()`.
