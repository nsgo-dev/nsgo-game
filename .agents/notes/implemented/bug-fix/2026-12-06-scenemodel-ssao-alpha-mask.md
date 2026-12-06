# Agent Note: SSAO alpha-mask depth prepass

Status: implemented

## Problem

The scene-model SSAO depth prepass treated every opaque-queue draw as solid geometry. Alpha-mask materials therefore wrote depth for texels that the main material shader discards, making transparent cutout areas falsely occlude ambient light and image-based lighting.

## Decision

The prepass keeps the vertex-only pipeline for opaque materials and adds alpha-aware variants for mesh and terrain foliage cutouts. The variants carry the material texture and per-draw UV transform, multiply sampled alpha by the base-color factor, and discard below the material cutoff before writing depth. Mirrored and double-sided variants use the same culling choices as the existing prepass.

## Alternatives considered

Skipping alpha-mask geometry would avoid false occlusion but would also remove valid occlusion from surviving cutout texels. A post-process correction cannot recover which texels were discarded after depth has already been written.

## Consequences

SSAO now matches the main pass for alpha-mask surfaces across ordinary meshes and terrain foliage. Alpha-mask draws incur a texture sample in the depth prepass, while opaque draws retain the cheaper vertex-only path.
