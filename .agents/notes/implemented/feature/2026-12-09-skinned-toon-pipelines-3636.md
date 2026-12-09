# Agent Note: skinned toon shading and outline pipelines

Status: implemented

## Problem

`render3d`'s cel/toon path (`ToonWGSL`, `ToonOutlineWGSL`, `ToonRenderer`) took only `MeshVertexLayout` vertices at groups 0 to 2, so an animated `GPUSkinnedMesh` with a `GPUSkinPalette` could not be cel-shaded or outlined without a hand-written pipeline (nsgo-dev/nsgo-game#3636).

## Decision

- `ToonSkinGroup = 3` holds the joint palette, after the camera, toon material and toon scene groups: the last of the four bind groups WebGPU and WebGL 2 guarantee, as `LitPBRSkinGroup` is for lit PBR.
- `ToonSkinnedWGSL` and `ToonSkinnedOutlineWGSL` reuse the static shaders' declarations and fragment stages verbatim; only the vertex stage differs. The WGSL is assembled from shared constants (`toonDeclarationsWGSL`, `toonFragmentWGSL`, `toonOutlineDeclarationsWGSL` with a `toon_outline_clip` extrusion function), so a fix to banding or outline extrusion reaches both variants.
- The skinned vertex stages skin first and then apply `ToonSceneUniform`'s model and normal matrices, the convention of `LitPBRSkinnedWGSL`: identity with world-space joints from `SkinJointMatrices`, or the mesh node's world matrix with anim3d's mesh-local joints.
- `ToonPipelineOptions.SkinLayout` selects the skinned shader and `SkinnedVertexLayout`, mirroring `LitPBRPipelineOptions.SkinLayout` and `MaterialPipelineOptions.SkinLayout`.
- `ToonRendererOptions.SkinLayout` makes `NewToonRenderer` build the two skinned pipelines as well; `ToonRenderer.DrawSkinned` takes `ToonSkinnedDraw{Mesh, OutlineMesh, Palette, Material, Transform}`. `Draw` and `DrawSkinned` share one `record` routine, so both use the frame's per-draw uniform slots the same way and can be mixed in one frame.

## Alternatives considered

1. **Always build the skinned pipelines in `NewToonRenderer`**: simpler to call. Rejected because a palette layout must exist first and most toon renderers draw static meshes, so it would compile two more shaders for nothing.
2. **Copy the static shader text into separate skinned constants**: no refactor of `ToonWGSL`. Rejected because the banding, specular, rim and outline code would then exist twice and drift.
3. **Face SDF shadow mode** (the issue's optional second item): not done here. It changes `ToonMaterial`'s uniform block and needs a texture binding and head axes, which is a separate format and API decision; the docs say it is not included yet.

## Consequences

- **Benefits**: skinned characters get cel shading, ramp, specular, rim and outlines in world or clip space with the static path's exact math, on every backend that runs the static toon shaders.
- **Costs**: a skinned toon draw uses all four guaranteed bind groups, so there is no room for another group (fog, shadows) on that path.

## Verification

- `pkg/render3d/toon_skinned_test.go`: `TestSkinnedToonMatchesCPUSkinnedToon` draws CesiumMan posed at 0.6 s through `DrawSkinned` with world-space joints and identity, and with mesh-local joints and the mesh node's world matrix, with world-space and clip-space outlines, and compares each with the CPU-skinned mesh drawn by `Draw` on the software device; the bind pose must differ. `TestSkinnedToonPipelinesAndErrors` builds both pipelines directly and checks the error cases.
- `go tool nsgo test ./pkg/render3d/...` and `go tool nsgo check ./pkg/render3d/...` pass.
