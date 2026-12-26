# Agent Note: Each map reads its own UVs on the standard path

Status: implemented

## Problem

A vertex carries one UV, and the standard pipelines sampled every map at it. [A set all maps share](2026-12-26-shared-uv-set-5170.md) can be uploaded as that UV, but a material whose maps read different sets or transforms still went to the [surface-map pipeline](../architecture/2026-12-22-render3d-uv-transforms-surface-maps-4265.md), without shadows, lobes, decals and SSAO. The maps of the lobes had no UVs of their own anywhere: loading a glTF dropped their `texCoord` and `KHR_texture_transform`. Skinned, transmissive and toon parts baked the base color's coordinates and read every other map there, sets above 1 read set 0, and an alpha-masked map's shadow ignored the rotation of its transform (#5170).

## Decision

- **The vertex UV is the base color map's** (`vertexTextureUV`), or without one that of the core maps when they agree. The passes that sample only the base color, which are the shadow, depth prepass, outline and picking ones, therefore need no change.
- **A slot-UV variant samples the other maps** (`slot_uvs.go`). `drawsSlotUVs` finds a map that reads other coordinates than the vertices carry. The part then draws with a variant of the pipeline it would use anyway: the vertex stage passes the untransformed vertex UV and a second set, from a vertex buffer of its own, and the fragment stage samples each map at the set and through the affine rows of its slot. The rows follow the probe uniform in the part's own, larger buffer, so no bind group layout changes. `TextureUV` numbers two sets, so one more buffer is enough.
- **Variants are made from the assembled WGSL**, as the clipped, flat-shaded and blend variants are, on first use and before those derive from them. `slotUVWGSL` names each text it replaces and fails when one is missing, and a test runs it over every shader the renderer assembles.
- **Tangent-space maps keep their own frame.** The mesh's tangents belong to the set the normal map reads (`tangentUVSet`), so the signs of a mirrored transform apply per map rather than in the vertex stage. A clear coat's normal map on the other set takes its frame from the screen-space derivatives of that set, since a mesh has one tangent per vertex. Parallax shifts every map on the height map's set; how far the other set moves is unknown in the fragment.
- **`Material.LobeUVs` holds the lobes' UVs**, and is nil when they read the vertex UV, so materials keep their cost and code built without it keeps its picture. Its entries are absolute, because a merged one could not say "set 0, untransformed" under a `UVTransform`. `LobeTextureUVs` resolves it for `lightbake`, and `ExportGLB` writes it back.
- **Sets above 1 are reordered, not baked.** The primitive's sets are numbered so that the two its materials read, variants included, come first (`orderUVSets`), and the others stay after them. One set for all maps is still baked, as before.
- **Skinned parts with such maps are skinned on the CPU.** The GPU-skinned shaders and the merged and instanced draws keep one UV, and the choice between them already depends on the material.
- **Shadow cutouts take the rotation** in the spare range of the parameter that marks triplanar projection, so uniforms without one keep their bytes. Foliage and `GPUPicker` read it too.

## Alternatives considered

- **A second UV and rows in every standard shader**: no variants, but every material would pay the varying, the uniform and the arithmetic, and all goldens would move.
- **Two UVs in the interleaved vertex layout**: the layouts are public in `render3d`, and shared by passes that need neither.
- **Shadows, lobes and decals in the surface-map shader**: a second copy of the standard lighting, without transmission and toon.

## Consequences

- A material whose maps share the vertex UV compiles no variant and keeps its buffers, bind groups and picture. A mixed one keeps a probe buffer about 600 bytes larger and a second UV buffer per mesh.
- Of three or more distinct sets in one material, the maps outside the first two read the first.
- Lightmapped parts, drawables with explicit instances, foliage, HLOD proxies and the extended MToon shader still sample every map at the base color's UV.
- Testing: `slot_uvs_test.go` moves each core and lobe map, alone and together, to another set through a transform that takes its coordinates back, and requires the picture with every map on set 0, rigid, morphed, skinned on either path, masked and transmissive. It also covers an animated morph of the second set, a turned cutout's shadow and an export round trip.
