# Agent Note: Multi-LOD voxel meshing, palette bit-packed chunks, colored RGB block light, and non-cube block shapes

Status: implemented

## Problem

`pkg/voxel` previously stored every chunk as a dense `[]BlockID` (512 KB for a `64^3` chunk regardless of block variety), meshed only at 1:1 full resolution without distant LODs or boundary skirts, propagated only monochrome 4-bit block light tinted uniformly by `LightStyle.BlockColor`, and emitted only full-cube quads with no per-voxel orientation or state metadata. Building on [3D voxel chunks, greedy meshing, and YAML world persistence](./2026-11-24-voxel-chunks-and-meshing.md), [Voxel sky and block light propagation](./2026-11-25-voxel-sky-and-block-lighting.md), and [Incremental chunk streaming and off-world pre-lighting for voxel.World](./2026-12-09-voxel-chunk-streaming-3785.md), all four capabilities are needed together without breaking backwards compatibility, YAML determinism, or single-chunk edit performance.

## Decision

Extend `pkg/voxel` across four orthogonal, composable subsystems while keeping all existing APIs, monochrome `Emissive` behavior, and `voxel.v1` YAML files backwards-compatible:

- **Palette + bit-packed chunk storage (`pkg/voxel/palette.go`, `chunk.go`)**:
  - Replace `Chunk.blocks []BlockID` with `palettedBlocks` supporting power-of-two bit widths `0` (uniform single-block chunk with zero `[]uint64` data words), `1`, `2`, `4`, `8` (palette-indexed), and `16` (direct `BlockID` packing). Every bit width divides 64 evenly so entries never span word boundaries.
  - Maintain per-palette reference counts (`counts []uint32`) so single-block edits reuse freed slots in place without growing bit width and automatically collapse back to `0`-bit storage when a chunk becomes uniform. `Chunk.Compact()` tightens storage after bulk clears, and `newPalettedBlocksFromSlice` selects the exact minimal bit width on `PrepareChunks` / `SetChunks` / `FromDoc`.
  - `Chunk.Blocks()` unpacks cleanly for backwards-compatible callers; hot internal loops use `get` / `unpackRow` directly.
- **Multi-LOD distant chunk meshing with boundary skirts (`pkg/voxel/lod.go`, `mesh.go`)**:
  - `MeshOptions` adds `LODLevel` (`0..3` for 1x/2x/4x/8x downsampling via `LODStep`, clamped to `ChunkSize`), `SkirtDepth` (defaults to `LODStep(LODLevel) * VoxelSize`), and `DisableSkirts`.
  - Downsampling (`downsampleCell`) selects the majority non-air block per `step^3` cell, giving opaque full cubes priority over transparent/non-cube blocks and breaking ties deterministically by lowest `BlockID` while skipping `Air`. Because any cell containing an opaque voxel becomes solid, adjacent LOD 0 chunks never cull a face against a missing LOD cell.
  - Neighbor boundary culling at `LODLevel > 0` requires all `step x step` fine voxels on the touching neighbor face to be opaque (`neighborBoundaryAllOpaque`), and `emitLODSkirts` appends vertical outward-facing skirt quads along horizontal chunk edges of `FacePosY`/`FaceNegY` quads to eliminate T-junction cracks against LOD 0 neighbors.
- **Colored 12-bit RGB block lighting (`pkg/voxel/light.go`, `stream.go`, `mesh.go`)**:
  - Add optional `BlockDef.EmissiveRGB [3]uint8` (`0..15` per channel). When non-zero, it propagates through independent per-channel 4-bit R/G/B BFS packed into lazily-allocated `[]uint16` buffers (`Chunk.rgbLight` and `airLightChunk.rgbLight`, pooled via `rgbLightPool`) and suppresses scalar `Emissive` propagation so `LightStyle.BlockColor` never washes out RGB hues.
  - Worlds with zero RGB emitters keep `rgbChunkCount == 0`, allocating zero RGB buffers and running zero RGB BFS passes.
  - `World.BlockLight` / `Chunk.BlockLight` return `max(scalar, max(r, g, b))`, while `BlockLightRGB` exposes `[3]uint8`. `CombineLightColorRGB` takes `max(sky*SkyColor, scalar*BlockColor, rgb, Ambient) * aoScale`, matching `CombineLightColor` bit-for-bit when `EmissiveRGB` is unused.
  - `Mesher` widens greedy merge keys only when RGB light is present via a reusable `maskRGB []uint64` packing four 12-bit corners (48 bits) and supports smooth 4-voxel RGB corner averaging across chunk borders.
- **Non-cube block shapes and per-voxel state/orientation (`pkg/voxel/shape.go`, `block.go`, `chunk.go`, `format.go`)**:
  - Add `BlockShape` (`ShapeCube`, `ShapeSlab`, `ShapeStair`, `ShapeCross`, `ShapeFluid`, `ShapeCustom`) plus `ShapeBox` and `ShapeQuad` for custom sub-voxel models, and compact 1-byte `BlockState` packing 4-way horizontal `Facing` (bits 0..1), `BlockHalf` (bit 2), and `FluidLevel` `0..7` (bits 3..5).
  - `Chunk.states []BlockState` is allocated lazily only when a chunk holds non-zero state and freed when `nonZeroStates` returns to `0`. `World.GetState`, `World.SetState`, and `World.SetBlockWithState` manage state edits and mark border neighbors dirty on chunk-edge state changes.
  - Non-cube blocks always report `IsOpaque == false` and `IsFullCube == false` so they never cull adjacent opaque cube faces or cast full-cube AO, and they default to `LightOpacity: 0` (configurable `0..15`) so light illuminates their sub-voxel surfaces.
  - `WorldDoc` (`voxel.v1.json`) gains optional `omitempty` fields `BlockDoc.EmissiveRGB`, `Shape`, `ShapeBoxes`, `ShapeQuads`, and `ChunkDoc.StateRuns`, keeping existing v1 YAML files byte-for-byte compatible.

## Alternatives considered

- **Storing 12-bit RGB directly inside an expanded `[]uint16` light slice on every chunk (merging sky + RGB into 16 bits and dropping scalar block light)** — Simplifies storage to one slice per chunk, but doubles light RAM for every chunk even in monochrome worlds and breaks existing `LightStyle.BlockColor` tinting of legacy `Emissive` blocks (e.g., dynamically shifting torch tint at night without relighting). Keeping lazy `rgbLight []uint16` separate preserves zero overhead for monochrome worlds and exact `CombineLightColor` backwards compatibility.
- **3-bit or arbitrary-bit-width unaligned packing in `palettedBlocks`** — Saves ~25% RAM specifically for 5–8 unique blocks per chunk, but forces cross-word bit-straddling reads/writes on every voxel lookup. Restricting bit widths to divisors of 64 (`0, 1, 2, 4, 8, 16`) keeps inner loops branchless and still achieves >8x RAM reduction on uniform and low-variety `64^3` chunks.
- **Stitching LOD transitions with marching-cube / transition-cell geometry instead of boundary skirts** — Produces watertight topology without extra hidden geometry, but depends on knowing every neighbor chunk's active LOD level at mesh time (forcing remeshes whenever a camera moves and neighbor LODs change). Boundary skirts with conservative `neighborBoundaryAllOpaque` culling let each chunk mesh independently for its own `LODLevel` with zero cross-LOD remesh cascades.
- **Bumping the YAML schema to `voxel.v2.json` for `emissiveRGB`, `shape`, and `stateRuns`** — Cleanly separates old and new fields, but `pkg/voxel` is still experimental and every new field is optional with `omitempty`, so extending `voxel.v1.json` in place avoids maintaining parallel v1/v2 loaders while keeping all existing v1 fixtures valid.

## Consequences

- **Benefits**:
  - Uniform `64^3` chunks drop from 512 KB to 6 bytes (>80,000x reduction) and 2-block `64^3` chunks drop to ~32 KB (16x reduction) with exact `Get`/`SetBlock` and YAML round-trips.
  - Distant LOD 1/2/3 chunks progressively reduce quad counts while maintaining valid outward CCW normals (`Mesh.Validate()`), lighting/AO parity, and crack-free boundary skirts against LOD 0 neighbors.
  - Colored RGB emitters propagate and smoothly blend across chunk borders with exact equivalence between incremental `SetBlock`, chunk streaming (`PrepareChunks`/`InsertPreparedChunks`/`RemoveChunks`), and `RecomputeLight`/`FromDoc`.
  - Slabs, stairs, cross-quad foliage, fractional fluids, and custom boxes/quads mesh with accurate neighbor culling, 4-way orientation + half/fluid states, and lossless YAML persistence.
- **Costs and known limits**:
  - `Chunk.Blocks()` now allocates and unpacks a `[]BlockID` snapshot rather than returning a direct backing slice; internal callers avoid it, and external callers inspecting individual voxels should prefer `Chunk.Get`.
  - Non-cube blocks use per-face flat voxel lighting and unoccluded AO (`3`) rather than sub-voxel smooth corner interpolation, keeping sub-voxel meshing simple and deterministic.
  - `World.IsSolid` and `Raycast` continue to treat solid non-cube blocks at whole-voxel granularity; sub-voxel collision hulls remain out of scope for this change.
