# Agent Note: morph targets carry TEXCOORD and COLOR deltas

Status: implemented

## Problem

glTF 2.0 lets a morph target displace any `TEXCOORD_n` and `COLOR_n` attribute its primitive has, and tools use this for scrolling decals, blush and flush shape keys, and wear masks driven by a weight. `gltf.Document` read only `POSITION`, `NORMAL` and `TANGENT` from targets, so those deltas were dropped on import, never drawn, and missing from `scenemodel.ExportGLB`, which broke a round trip (#5003).

## Decision

`gltf.MorphTarget`, `render3d.MorphTarget` and `scenemodel.MorphTarget` each gained `TexCoords [][]math3d.Vec2` and `Colors [][]math3d.Vec4`, indexed by set number with nil for an absent lower set. A `TEXCOORD_n` or `COLOR_n` target attribute is read only when it uses the canonical name and the base primitive has the same attribute, as the spec requires; a VEC3 color delta reads with W 0. Decoded bytes are charged against the existing decode budget and values must be finite.

Set numbers follow what `ExportGLB` writes: UV set 0 is `Mesh.UVs`, 1 is `Mesh.UV2s`, 2 and up are `Mesh.ExtraUVs`; color set 0 is `Part.VertexColors` (`Mesh.LinearColors`), 1 and up are `Mesh.ExtraColors`. On import, the part's UV set 0 is the base color texture's `texCoord` and set 1 the lightmap one, so `scenemodel.Build` maps the glTF target's sets through the same choice, and UV deltas on a `KHR_texture_transform`ed set go through the transform's linear part only. `newMorphMesh` refuses a target set the part lacks with `ErrInvalidMesh`.

`render3d.MorphTexCoords` and `render3d.MorphColors` blend one set; morphed colors are clamped to [0, 1], and only when a target applies. `GPUMorphMesh` blends UV set 0 into its 32-byte vertex buffer on the CPU. scenemodel morphs the rest where it already rebuilds vertex data: the colored aux buffer, CPU skinning (`partSkinState`), `PosedMesh`, envelope skin baking, and tangent regeneration, which now sees morphed UVs. The GPU morph table packs UV set 0 deltas as an optional fourth texel per target (stride up to 4, offset in a new `meta.w` bit field) and `morph_uv` applies them in the bundled WGSL, so `NewPartGPUMorphSkin` draws them too.

`ExportGLB` writes each part's base sets restored from the morphed pose (current minus weighted deltas while unedited) and writes `TEXCOORD_n` / `COLOR_n` target accessors only for sets the primitive also writes, dense or sparse through the same encoder as `POSITION` deltas. A morph mesh without these deltas hashes, encodes and exports exactly as before, so existing goldens stay byte-identical.

## Alternatives considered

### Store deltas only on the first UV and color set

Covers most authored content with simpler fields. Rejected because glTF allows any set, scenemodel already exports `ExtraUVs` and `ExtraColors`, and a round trip would silently lose the rest.

### Morph every set on the GPU

Would keep CPU work off the frame. Rejected for now because only UV set 0 reaches the shared 32-byte layout; colors live in the colored aux buffer that scenemodel already refreshes on the CPU, and extra sets have no vertex attribute to morph.

## Consequences

- **Benefits**: shape keys that move UVs or vertex colors import, draw, pose and export losslessly; the validator accepts the result.
- **Costs**: the `meta.w` bit field in the GPU morph uniform moved from 2-bit to 3-bit stride (normal offset at bit 3, tangent at 5, UV at 7), so a custom shader that decoded it itself instead of calling the bundled `morph_*` functions must use the new shifts. `InstancedMorphMesh` packs UV deltas but its built-in shaders do not sample UVs. `gltf.ApplyMorphWeights` still blends only positions, normals and tangents.
- **Verification**: `pkg/gltf/morph_texcoord_color_test.go` reads normalized TEXCOORD and VEC3 COLOR deltas and ignores a set the base lacks; `pkg/render3d/morph_texcoord_color_internal_test.go` checks half-weight blending, validation, the `GPUMorphMesh` vertex buffer and the GPU table's `morph_uv` on a rendered quad; `pkg/scenemodel/morph_texcoord_color_test.go` round-trips through `ExportGLB` and `Load`, checks half deltas in `PosedMesh` and in rigid and skinned renders, refuses sets a part lacks, and compares `testdata/export/morph_uv_color.glb`, which the Khronos validator 2.0.0-dev.3.10 passes with no errors or warnings.
