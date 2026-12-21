// Package voxel is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package voxel provides chunked 3D voxel worlds with palette + bit-packed
// chunk storage, greedy meshing, multi-LOD distant chunk meshing with boundary
// skirts, cross-chunk face culling, incremental per-voxel sky, scalar, and
// 12-bit colored RGB block light propagation, non-cube block shapes with
// per-voxel state/orientation metadata, incremental dirty-chunk remeshing,
// DDA voxel raycasting, MagicaVoxel (.vox) multi-model scene/material loading,
// and deterministic versioned YAML persistence.
//
// Coordinates follow [github.com/nsgo-dev/nsgo-game/pkg/math3d] and
// [github.com/nsgo-dev/nsgo-game/pkg/render3d]: right-handed Y-up space
// (+X right, +Y up, -Z forward), with counter-clockwise front-facing triangles.
// Voxel (x, y, z) occupies the world-space cube from (x, y, z)*VoxelSize to
// (x+1, y+1, z+1)*VoxelSize.
//
// Editing a block with [World.SetBlock] updates sky and block light (0..15
// each) incrementally across chunk boundaries, marks the edited chunk dirty,
// and marks adjacent existing chunks dirty only when face visibility, ambient
// occlusion, or lighting changes across their boundaries. For streaming worlds,
// [World.SetChunk] / [World.SetChunks] and [World.RemoveChunk] /
// [World.RemoveChunks] insert or unload chunks incrementally, and
// [PrepareChunks] + [World.InsertPreparedChunks] pre-lights chunk batches off
// the world (for example on a worker goroutine) so insertion only stitches
// seams; removed coordinates come back from the next remesh as Empty() meshes,
// and a *[Chunk] held for a replaced or removed coordinate is detached. Call
// [Mesher.RemeshDirty] (or [World.RemeshDirty]) each frame to rebuild only
// affected chunks into [github.com/nsgo-dev/nsgo-game/pkg/mesh3d.Mesh] buffers,
// with [ChunkMesh.VertexColors] for vertex-shaded render3d.ColoredMesh uploads.
package voxel
