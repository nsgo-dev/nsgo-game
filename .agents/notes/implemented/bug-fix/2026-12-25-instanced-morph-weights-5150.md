# Agent Note: Renderer draws instanced drawables at their morph weights

Status: implemented

## Problem

`Renderer` uploaded an [instanced drawable's](../feature/2026-12-21-gltf-mesh-gpu-instancing-4078.md) mesh once and never applied morph weights to it, so a morphed glTF node with `EXT_mesh_gpu_instancing` stayed frozen at the shape it was built at (#5150). `Drawable.PosedMesh`, the exporters and the path tracer did apply them, so the raster image, picking and bounds disagreed with every other consumer.

## Decision

A part of an instanced drawable that has targets registers a `render3d.GPUMorphMesh` of its own through `acquireMorphMesh`, as an unskinned part does, instead of the mesh shared by `MeshID`. `syncInstancedMorphs`, called from `syncMorphMeshes`, blends it on the CPU and uploads it when the drawable's `morphGen` moved. The color, alpha blended and depth prepass draws all take the vertex buffer from that mesh slot, so none of them knows about morphs. `gpuInstanced.localBounds` is measured from the same meshes on the same change.

Pick collider, node `LocalBounds` and [`Built.WorldBounds`](2026-12-25-world-bounds-morph-targets-5146.md) hold the morphed parts at every instance and no longer the built shape. `Built.GeometryChanged` measures the node bounds at the current weights for plain and instanced drawables alike.

The mesh carries no tangents, vertex colors or outline, because the instanced pipelines draw none of them. Without those buffers a weight change writes one buffer per part.

## Alternatives considered

- **Blend in the vertex shader from a morph table (`render3d.GPUMorphTable`).** It would avoid the vertex upload for meshes that change every frame, but it needs a second instanced pipeline family for one case.
- **Keep the shared mesh and morph it in place.** Two drawables that share a `MeshID` would then overwrite each other's shape.
- **Per-instance weights.** The extension has no attribute for them; a glTF node's weights belong to the node.

## Consequences

Each instanced drawable with targets holds its own vertex and index buffers and a CPU copy of its targets. A weight change costs one blend per part whatever the instance count, plus one walk over the instances for the bounds, and one triangle copy per instance when a mesh collider is attached. Drawables without targets keep the shared mesh and do no work per frame.

Instanced drawables still cast no shadows, draw no outline and no coarser LOD level, so there is nothing to morph in those passes.

## Verification

`TestInstancedMorphDrawsLikeSeparateDrawables` compares two instanced drawables that share a `MeshID` at different weights with the same boxes drawn one by one, opaque, blended and with ambient occlusion. `TestInstancedMorphIsCulledAtMorphedShape` and `TestInstancedMorphMovesPickAndBounds` move every instance out of its rest box, and `TestInstancedMorphSyncOnlyOnChange` requires a sync without a change to allocate and upload nothing.
