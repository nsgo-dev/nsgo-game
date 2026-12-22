# Agent Note: scalable GPU skinning via bone textures and instanced skinned meshes

Status: implemented

## Problem

GPU skeletal skinning in `pkg/render3d/skin.go` had three structural limits that blocked `scenemodel.Renderer` from running GPU skinning and prevented large humanoid/VRM rigs or animated crowds (nsgo-dev/nsgo-game#4292):

1. `MaxSkinJoints = 128` rejected any glTF skeleton with >128 joints as `ErrInvalidSkin` in `SkinnedMeshFromGLTF`, `SkinnedMesh.Validate`, and `SkinJointMatricesWithTransform`.
2. `LitPBRSkinGroup = 3` collided with `FogGroup`, `IBLGroup`, and `ShadowGroup` under WebGPU/WebGL 2's 4-bind-group limit, while `SkinnedVertexLayout` omitted tangents, linear vertex colors, and UV2s. Consequently `scenemodel.Renderer` ran CPU `skinMeshCPU` and re-uploaded every visible skinned mesh's entire vertex buffer every frame.
3. No GPU-instanced skinned draw path existed: `MultiMesh` only wrapped rigid `*GPUMesh` and `GPUSkinPalette` held one skeleton.

## Decision

We add a portable 2D `FormatRGBA32Float` bone-matrix texture (`GPUBoneTexture`), a 104-byte full-parity interleaved vertex layout (`FullSkinnedVertexLayout` / `GPUFullSkinnedMesh`), combined Group 2/Group 3 layouts (`GPUScalableSkinDraw`, `GPUScalableSkinEnv`), single-draw instanced skinned crowds (`InstancedSkinnedMesh` / `MultiSkinnedMesh`), and default GPU skinning wiring in `scenemodel.Renderer`.

### Data layout and WGSL contract

- **Joint limit**: `MaxBoneTextureJoints = 4096` is accepted by `SkinnedMesh.Validate`, `SkinnedMeshFromGLTF`, `SkinJointMatricesWithTransform`, and `GPUBoneTexture`. `MaxSkinJoints = 128` remains unchanged on `GPUSkinPalette` and `AppendJointMatrices` for backward compatibility.
- **2D bone texture**: `GPUBoneTexture` packs 4 `FormatRGBA32Float` texels (columns 0..3) per `mat4x4<f32>` in a row-wrapped 2D texture (width a multiple of 4 within `MaxTextureDimension2D`), sampled in WGSL strictly via `textureLoad` without compute shaders or vertex storage buffers on backends where `dev.SupportsFormat(gpu.FormatRGBA32Float)` is true (with automatic CPU skinning fallback when unavailable). Blending accumulates the four `vec4<f32>` columns explicitly (avoiding matrix-scalar multiply / matrix-matrix add unsupported in NSGo's software GPU VM).
- **Normal & tangent skinning**: `bone_skin_transform_normal` normalizes column vectors by their max length before computing the 3x3 cofactor/determinant inverse-transpose so non-uniform scale, tiny scales (`0.001`), and mirrored transforms (`det < 0`) never underflow or invert shading. `bone_skin_transform_tangent` re-orthogonalizes the skinned tangent against the skinned normal, guards `normalize(0)`, and flips `.w` handedness when `det < 0`.
- **No Group 3 collision**: In `render3d`, `GPUScalableSkinDraw` packs `PBRDrawUniform`, dynamic-offset `BoneTextureUniform`, `skin_bone_tex`, and optional normal map into Group 2 (`PBRDrawGroup`), leaving Group 3 (`ScalableSkinEnvGroup`) for `GPUScalableSkinEnv` (simultaneous Fog + DirectionalShadow + IBL). In `scenemodel.Renderer`, `skinDrawLayout` extends Group 2 (`drawLayout` bindings 0..5) with `@binding(6)` dynamic `BoneTextureUniform` and `@binding(7)` `skin_bone_tex`, keeping Group 0 (Camera), Group 1 (Scene lights/shadows/fog/SSAO/clustered/CSM), and Group 3 (Material/normal map) unchanged.
- **Same-encoder isolation & scope ownership**: `GPUBoneTexture` and `InstancedSkinnedMesh` suballocate sequential uniform slots, texture rows, and instance vertex slices within an encoder, stage growth allocations atomically, retire replaced buffers/textures/bind groups until `BeginFrame()` / `Close()` (never closing mid-encoder), clear `frameReset` on `Bind`/`Draw` so Frame 2 unchanged Draw 1 + dirty Draw 2 never collide, wrap all `core.Scope` child/cleanup/GPU-creation calls in `s.Run(...)`, and track every GPU allocation in `render3d.Resources()`.
- **Instanced skinned meshes**: `FullSkinnedVertexLayout` (locations 0..7, 8 attributes) plus `SkinnedInstanceLayout` (locations 8..13, 6 attributes: model matrix, sRGB RGBA8 color decoded to linear in Lit PBR, `uint32x4` bone metadata with `.x = boneOffset`) total 14 attributes (within WebGPU's 16-attribute limit) and support both per-instance poses (`boneOffset = i * jointCount`) and shared pose slots (`SetInstancesWithSharedPoses`).
- **`scenemodel.Renderer` default GPU skinning**: Standard skinned parts use `GPUFullSkinnedMesh` + `GPUBoneTexture` by default across main passes and all four shadow maps (`DirectionalShadowMap`, `CascadedShadowMap`, `SpotShadowAtlas`, `PointShadowMap`) with zero per-frame full vertex-buffer re-uploads (`SkinVertexUploadCount() == 0`), falling back to CPU `skinMeshCPU` automatically when `RendererOptions.DisableGPUSkinning` is set, `FormatRGBA32Float` is unsupported, a `*scene3d.MeshCollider` requires deformed CPU triangles, or specialized passes (morph+skin, outlines, SSR/SSAO depth prepass, alpha-mask cutout shadows, custom/toon/feature shaders) are active. `Drawable.PosedMesh` always remains available for CPU readback.

## Alternatives considered

1. **Vertex-stage storage buffer (`var<storage, read>`) for bone matrices**: simpler indexing than 2D texel wrapping. Rejected because WebGL 2, OpenGL ES 3.0, and `NoGPUCompute` configurations lack vertex storage buffers, whereas `FormatRGBA32Float` 2D textures with `textureLoad` run identically across every backend including NSGo's software GPU.
2. **Keep skinning at Group 3 and merge Fog/IBL/Shadow into Group 1 in `render3d`**: avoids a composite Group 2 layout. Rejected because it would break existing `GPULightBuffer` (Group 1) contracts across standalone `render3d` callers, whereas packing skinning into Group 2 mirrors `scenemodel.Renderer`'s existing per-draw Group 2 extension pattern (`foliageDrawLayout`).
3. **Replace CPU `skinMeshCPU` completely in `scenemodel.Renderer`**: eliminates the fallback code path. Rejected because `scene3d.MeshCollider` raycasts, inverted-hull outlines, morph+skin combinations, and devices without `FormatRGBA32Float` still rely on CPU-deformed vertex buffers and `PosedMesh`.

## Consequences

- **Benefits**: Skeletons with >128 joints (up to 4,096) upload and render on GPU without `ErrInvalidSkin`; `scenemodel.Renderer` eliminates per-frame full vertex-buffer uploads for standard skinned characters while retaining full shadows, fog, IBL, normal-map tangents, and vertex colors; animated crowds render in a single instanced draw call (including shadow passes).
- **Costs**: `GPUBoneTexture` requires `FormatRGBA32Float` support (falling back to CPU skinning when unavailable); `GPUFullSkinnedMesh` uses 104 bytes/vertex (vs 64 bytes for `GPUSkinnedMesh`) to carry tangents, linear vertex colors, and UV2s in one static upload.
- **Verification**: Covered by `pkg/render3d/skin_scalable_test.go` (256-joint glTF vs CPU parity, simultaneous PBR/shadow/fog/IBL/tangent/color/LinearOutput/ReversedZ, 4-instance crowd with `0.001` scale and `det < 0` + shadow pass, Frame 2 same-encoder isolation + mid-encoder growth, `core.Effect` scope survival and zero `Resources()` leaks) and `pkg/scenemodel/skin_gpu_test.go` (256-joint `scenemodel.Renderer` parity with `SkinVertexUploadCount() == 0`, `PosedMesh` readback, and dynamic Add/Remove/Close zero-leak checks).
