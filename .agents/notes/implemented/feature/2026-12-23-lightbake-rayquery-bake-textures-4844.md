# Agent Note: GPU RayQuery Baking for Textured, Vertex-Colored, Triplanar Materials and Spot Cookies

Status: implemented

## Problem

`canUseFullRayQueryBake` in `pkg/render3d/lightbake/rayquery.go` previously forced lightmap and probe bakes back onto the CPU path tracer whenever any material used a diffuse/albedo color texture (other than constant-RGB `AlphaMask` cutouts), an emissive texture, vertex colors, or triplanar projection, or whenever any spot light projected a cookie. Because almost every real scene uses textured albedo, GPU `RayQuery` baking rarely ran in practice.

## Decision

The `RayQuery` compute shaders (`rqCommonWGSL`, `rqLightmapWGSL`, `rqProbeSHWGSL`, `rqProbeValidityWGSL`, `rqCameraBatchWGSL`) evaluate textured diffuse/emissive materials, vertex colors, object-space triplanar projection, textured/vertex-colored/triplanar `AlphaMask` cutouts, and spot light projector cookies directly on the GPU within WebGPU's 8-storage-buffer-per-stage baseline:

- **Deduplicated RGBA8 texture storage buffer (`textures`, binding 7)**: replaces the alpha-only `alpha_masks` buffer. Packs straight-alpha RGBA8 pixels (`R | G<<8 | B<<16 | A<<24`) for base color textures, emissive textures, and spot projector cookies behind a compact 4-`u32` header table (`dataOffset`, `width`, `height`, `0`), capped at `rqMaxTexturePixels` (32M pixels = 128 MiB, or the device's `MaxStorageBufferBindingSize`). Color reads decode sRGB-to-linear per texel before bilinear interpolation to match `decodeRGBATexture` and `spotCookie.sampleLinearRGB`; alpha-mask tests read only the alpha channel without sRGB `pow` calls.
- **Material & per-triangle attribute buffer (`materials_aux`, binding 9)**: packs per-material metadata (6 `vec4<u32>`s per material, extended from 4 by [high-throughput GPU RayQuery camera path tracing](2026-12-23-lightbake-gpu-camera-pathtracer-4843.md): pre-scaled diffuse albedo `(1-Metallic)*BaseColor`, `Alpha`, `Emissive`, `AlphaCutoff`, normalized `UVTransform`, base/emissive/metallic-roughness/occlusion texture indices, packed wrap/filter sampler bits, material flags, raw `BaseColor`, `Metallic`, `Roughness`, and `OcclusionStrength`) followed by optional per-triangle linear RGBA vertex colors (3 `vec4`s per colored triangle) and object-space local corners (`pos[0..2]`, `normal[0..2]`, 6 `vec4`s per triplanar triangle). Storing `vec4<u32>` with `bitcast<vec4<f32>>` avoids NaN/subnormal canonicalization on `0xffffffffu` sentinel indices.
- **Compact `RQTri` (8 `vec4`s = 128 bytes)**: drops duplicated per-triangle `albedo`/`emissive`, stores UV0 in the `.w` lanes (already mapped when the material's maps share a rotation or the second set, see [each map at its own UVs](../bug-fix/2026-12-25-lightbake-texture-uv-sets-5169.md)), and packs `(flags, matIdx, vcolorOffset, localOffset)` into a `vec4<u32>` `meta` field. Triplanar projection uses object-space interpolated position and normal (`|n|^4` normalized weights, YZ/XZ/XY planes with `UVTransform`) matching `cameraMaps.triplanarCoord`.
- **Spot light projector cookies in `RQLight` (9 `vec4<f32>`s = 144 bytes)**: appends rows 0, 1, and 3 of `spotCookie.vp` plus a cookie selector (`-2` = none, `-1` = frustum-clipped white cookie, `>= 0` = texture index in `textures`) so both `eval_direct_lights` and `bake_probes` match `spotCookie.eval` identically.
- **Lights of finite size (#5278)**: a point or spot light's radius takes the `RQLight` lane that holds an area light's height, and the tangent and cosine of a narrowed area light's half spread take two free lanes beside the cookie selector, so the stride is unchanged. `sample_sphere_light` and `sample_spread_light` draw the same directions with the same weights as `sampleSphereLight` and `sampleSpreadLight`. The CPU computes a sphere's solid angle in 64 bits; the shader multiplies it out against the sphere's area first, which keeps a light far smaller than its distance exact in 32. The full camera shader has no such sampling and keeps its fallback.
- **Observability**: `Stats.Device` (`"gpu-rayquery"` or `"cpu"`) and `Stats.FallbackReason` expose which backend ran and why a GPU-enabled bake fell back to CPU.

Related prior design: [RayQuery baking and tetrahedral probes](2026-12-22-lightbake-rayquery-tetra-probes-4401.md).

## Alternatives considered

- **2D texture array (`texture_2d_array<f32>`)**: requires resizing all material textures and spot cookies to a common resolution (losing sharpness or wasting VRAM) and still needs separate samplers for nearest/bilinear and repeat/clamp/mirror combinations.
- **2D texture atlas**: adds rectangle-packing complexity, gutter padding, and manual wrap-mode emulation inside sub-rects; repeat/mirror wrapping across atlas sub-rectangles is error-prone compared to exact texel wrapping over a flat `u32` storage buffer.
- **Separate storage buffers for materials, vertex colors, and triplanar local corners**: would exceed WebGPU's baseline `maxStorageBuffersPerShaderStage = 8` limit (the pipeline already binds 7 storage buffers before adding materials). Packing materials + optional per-triangle attributes into binding 9 keeps the total at 8 storage buffers.

## Consequences

- **Benefits**: Real scenes with diffuse/emissive textures, UV transforms, wrap/filter modes, vertex colors, triplanar projection, and spot cookies now stay on GPU `RayQuery` for both lightmaps and light probes, matching CPU results within Monte Carlo tolerance (and within 1% for deterministic direct-only spot cookies). `RQTri` shrinks from 144 bytes to 128 bytes per triangle.
- **Costs**: Manual bilinear filtering and sRGB decoding in WGSL compute shaders is slightly slower than hardware texture units, and total unique texture pixels per scene are bounded by `rqMaxTexturePixels` (128 MiB, falling back to CPU cleanly if exceeded). Non-effect `AlphaBlend` and point cubemap projector cookies remain on CPU.
