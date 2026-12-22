### Added

- `game/scene3d`: extended `RayHit` with `Barycentric`, `HasBarycentric`, `UV`, `HasUV`, `InstanceID`, and `ElementIndex`, added `DetailedCollider`, a thread-safe lazy local triangle BVH, `UVs`, and `CullBackfaces` to `MeshCollider`, and added BVH-accelerated `InstancedCollider`, `LineCollider`, and `PointCloudCollider` (#4287).
- `game/scenemodel`: wired UV0 coordinates and live unskinned morph-target bounds/collider sync into `AttachMeshColliders` and `Drawable.SetMorphWeights`, added `NewMultiMeshCollider` / `NewMeshColliderFromMesh`, and added collision-free 32-bit `GPUPicker` (`PickID`, `PickRect`, `EncodePickRect`) supporting instancing, alpha-mask cutouts, morphed/skinned meshes, custom WGSL vertex displacement, and forward/reversed-Z depth (#4287).
