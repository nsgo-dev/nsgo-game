# Agent Note: GPU skinning for toon, outline, depth and masked shadow passes

Status: implemented

## Problem

`scenemodel.Renderer` skinned on the GPU only for the plain PBR pipelines. Cel shading, an outline, SSAO, SSR or an alpha-masked material moved a part to the CPU path, which skins and uploads every vertex each frame, and nothing reported it (#5128). Even a GPU-skinned part ran its vertices through the CPU to measure exact bounds. Variance and contact shadows silently left GPU-skinned parts out, and a colored shadow drew their rest pose.

## Decision

- `Renderer.skinnedPipeline` derives the skinned variant of any recorded pipeline from its description: `render3d.SkinVertexStageWGSL` rewrites the vertex entry to read `GPUFullSkinnedMesh` and skin with the bone texture, and the part's draw group is swapped for the one that also holds the bones. Variants are made after blend, render state and clipping variants, so those combine without more cases. They live with the clip variants and are pruned with their base.
- `render3d.SkinnedShadowCutoutMesh` is a third `ShadowCutoutMesh`. Its bones share the texture's bind group, because the cascaded map with clipping planes already uses all four groups.
- The outline mesh is made from smoothed rest normals and skinned, keeping the normal's length, which carries the width weight.
- `cpuSkinReason` names the reason for each fallback, and `FramePrepStats` counts them. Variance, contact and colored shadows are reasons, so those parts cast correct shadows.
- A GPU-posed part reports `skinReach`, the box its joints allow. Exact bounds are still measured for a `WorldSpace` skin, whose node's `LocalBounds` gameplay reads, and where the joints give no box.

## Alternatives considered

1. **A hand-written skinned shader for each pass**: no rewriting of WGSL text. Rejected because toon, MToon, outline, depth and SSR each have colored, masked, clipped and blended variants, and every later change to one would need a second copy.
2. **Skin once into a vertex buffer with a compute shader**: every pass would then draw an ordinary mesh. Rejected because the renderer supports backends without compute.
3. **Skinned casters for variance, contact and colored shadows too**: fewer fallbacks. Left out because each has its own caster shader and layout, and the CPU path draws them correctly.

## Consequences

- The directional shadow of a scene with GPU-skinned glTF parts is fitted to a looser box than `Built.WorldBounds`, so its texels are slightly larger, in exchange for no per-vertex work on the CPU.
- Outline normals are smoothed before skinning, so they differ slightly from the CPU path where the pose bends or stretches the mesh, which changes the corner angles smoothing weighs normals by, and where vertices at one position have different weights.
- `SkinVertexStageWGSL` depends on the shape of the renderer's vertex entries, one struct parameter named `in`; it returns an error for any other, and the part is then not drawn in that pass, which the parity tests catch.
- `pkg/scenemodel/gpu_skin_passes_test.go` compares both paths for each pass and requires no vertex upload.
