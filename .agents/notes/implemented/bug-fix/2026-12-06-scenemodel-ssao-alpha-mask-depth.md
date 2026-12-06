# Agent Note: SSAO depth prepass respects alpha-mask cutouts

Status: implemented

## Problem

The scene-model SSAO depth prepass used a vertex-only pipeline for every opaque-plan draw. Alpha-mask materials were therefore rasterized as solid triangles, and texels below their alpha cutoff wrote depth. SSAO treated those invisible texels as occluders.

## Decision

The mesh and terrain foliage depth pipelines now include a fragment stage that samples the material base texture with the per-draw UV transform and discards fragments below the encoded alpha cutoff. The pipelines bind the existing scene draw and material groups, so opaque and masked materials use the same material data as the main pass.

## Alternatives considered

### Skip alpha-mask geometry in the prepass

Skipping cutouts would avoid false occlusion but would also remove visible cutout surfaces from the depth buffer, weakening ambient occlusion around foliage and fences. Sampling the existing material keeps the depth representation faithful.

### Keep a vertex-only depth pipeline

The previous pipeline was compact, but it could not distinguish visible and discarded texels. It is unsuitable for alpha-mask materials.

## Consequences

Cutout surfaces contribute only their visible pixels to the SSAO depth buffer. Opaque materials retain the previous depth result, while transparent blend materials remain excluded from the opaque prepass. The prepass continues to use a single-sampled depth texture and portable fragment WGSL.
