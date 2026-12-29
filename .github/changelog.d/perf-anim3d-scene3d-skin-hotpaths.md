### Added

- `pkg/anim3d`: add zero-allocation `Player.SkinMatricesInto` and `Player.SkinMatricesForNodeInto` helpers for reusing caller-owned joint matrix buffers across frames.

### Changed

- `pkg/anim3d`: speed up skeletal animation frame evaluation with single-`Sincos` `fastSlerp`, pointer-based fused affine TRS world-matrix propagation, read-only interpolation-search hints in `Clip.Sample`, in-place `LayerStack` override blending, and affine FK in `ModifierStack` and `SpringBones`.
- `pkg/scene3d`: accelerate `BVH.QueryFrustum` with precomputed frustum planes and 6-bit active-plane coherency culling, branchless slab raycasts, reusable `BVH.Rebuild` scratch buffers, fused affine TRS propagation in `Scene.UpdateTransforms`, and O(1) parent visibility memoization.
- `pkg/render3d`: optimize `AppendJointMatrices`, `SkinJointMatricesWithTransform`, `GPUBoneTexture`, `InstancedSkinnedMesh`, `GPUCuller` CPU fallback, and `BatchedMesh.Prepare` with single-pass validation/packing, affine matrix fast paths, and redundant validation removal.
- `pkg/sceneformat`: reduce `Validate`, `ParseWith`, `Encode`, and `SceneDoc.Clone` overhead via specialized light/component validation fast paths, shared object-ID sets, and arena-backed scalar/string-slice cloning.
