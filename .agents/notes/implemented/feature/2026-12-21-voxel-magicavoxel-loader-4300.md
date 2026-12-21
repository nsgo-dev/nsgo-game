# Agent Note: Pure-Go MagicaVoxel (.vox) loader with scene graphs and palette materials

Status: implemented

## Problem

`pkg/voxel` previously only loaded and saved `nsgo-game`'s custom YAML `WorldDoc` format (`pkg/voxel/format.go`), leaving authors unable to import standard MagicaVoxel `.vox` assets directly into `*voxel.World` or greedy-meshed `mesh3d.Mesh` buffers without an offline conversion pipeline.

## Decision

Add a pure-Go RIFF `VOX ` parser and scene/world/mesh conversion layer in `pkg/voxel/vox.go` with zero new third-party dependencies and zero renderer/glTF import cycles (preserving `pkg/voxel`'s CPU-geometry package boundary from [Move ChunkMesh onto mesh3d.Mesh](../../implemented/architecture/2026-12-20-voxel-chunk-mesh-mesh3d-4202.md)):

- **Container & chunk parsing (`ParseVox`, `LoadVox`, `LoadVoxFS`)**:
  - Validates the 8-byte `"VOX "` header (versions `150` and `200`), root `"MAIN"` container bounds, non-negative chunk `contentSize`/`childrenSize` without integer overflow, and skips unknown chunks (`rOBJ`, `rCAM`, `NOTE`, `IMAP`, etc.) cleanly by exact declared byte size.
  - Parses `PACK` (validated without trusting it for allocation), paired `SIZE`/`XYZI` models (validating positive bounded dimensions `<= 2048`, exact voxel byte count, voxel bounds `< size`, and skipping `colorIndex == 0` air voxels), `RGBA` (mapping chunk entry `i-1` to palette slot `i` for `1..255`, falling back to the exact official MagicaVoxel 256-color default palette when omitted), `MATL` (`_diffuse`, `_metal`, `_glass`, `_emit`, `_blend`, `_media` plus `_weight`, `_rough`, `_spec`, `_ior`, `_ri`, `_att`, `_flux`, `_emit`, `_metal`, `_alpha`, `_ldr`; ignoring slot `256` which MagicaVoxel exports for the unused air entry), and scene graph chunks `nTRN`, `nGRP`, `nSHP`, `LAYR`.
  - Validates compact `_r` rotation bytes via `DecodeVoxRotation` (rejecting bit 7, row axis `3`, and duplicate row axes), verifies all node/model references, detects cycles and memoized subtree height (`> 64`) eagerly in `ParseVox` regardless of node ID order, selects an unreferenced root node (never selecting node `0` when referenced as a child), and bounds world materialization with a total node-visit cap (`262144`, defeating empty/hidden-leaf DAG hangs), expanded shape instance cap (`65536`), vertical voxel span bound (`8192`, preventing sky-light column OOM), placed voxel cap (`16M`), and volume-scaled chunk cap (`min(16384, 32M / ChunkSize^3)`, keeping scratch allocation <= 64 MiB across `ChunkSize` `4..64`).
- **Coordinate conversion & scene graph pivot (`VoxScene.World`, `VoxScene.WorldWithOptions`)**:
  - Converts MagicaVoxel right-handed Z-up coordinates (`+X` right, `+Y` depth, `+Z` up) to engine right-handed Y-up space via the proper `+1`-determinant rotation `(mx, my, mz) -> (mx, mz, -my)`.
  - Composes parent-child integer rotations and translations (`R_world = R_parent * R_local`, `T_world = R_parent * T_local + T_parent`) and rotates voxels around each model's continuous center using exact doubled-integer arithmetic (`u = (R*(2*v + 1 - size) + rotSize - 1) / 2`) before subtracting MagicaVoxel's `floor(rotSize / 2)` pivot, eliminating off-by-one drift across both odd and even model dimensions.
  - Registers one `BlockDef` per used palette index (`1..255`) with `BlockID == colorIndex` and `MaterialID == uint32(colorIndex)`, mapping glass/media/translucent colors to `Transparent` + low `LightOpacity` and `_emit`/`_blend` materials to `EmissiveRGB`.
  - Skips hidden `nTRN` nodes and hidden `LAYR` layers by default (`VoxWorldOptions.IncludeHidden` overrides) and selects multi-frame `_f` transforms/shapes via `VoxWorldOptions.Frame`.
- **Convenience greedy-meshed conversion (`VoxScene.BuildMesh`, `VoxScene.GreedyMesh`)**:
  - Reuses `pkg/voxel`'s existing `Mesher` (`WorldSpace: true`) to produce a combined `VoxMesh` containing a validated `mesh3d.Mesh` with world-space positions, normals, UVs, 8-bit sRGB `Mesh.Colors`, linear RGBA `Mesh.LinearColors` (modulated by AO/lighting when requested), and ascending `SubMeshes` partitioned by MagicaVoxel palette/material index (`1..255`).

## Alternatives considered

- **Converting `.vox` directly to `gltf.Document` or `render3d.Mesh` inside `pkg/voxel`** — Convenient for glTF-only callers, but `pkg/voxel` is a CPU geometry package verified by `TestCPUGeometryPackagesDoNotDependOnRenderer` to stay independent of `render3d` and GPU/audio stacks, and importing `pkg/gltf` would pull glTF encoders into every voxel game. Returning `VoxMesh` backed by `mesh3d.Mesh` (the same CPU mesh type `render3d` aliases and `gltf.Primitive` maps from) plus `SubMeshes`, `Palette`, and `Materials` serves both `render3d` and `gltf` callers with zero new coupling.
- **Mapping MagicaVoxel Z-up to Y-up via `(mx, mz, my)` without negating Y** — Keeps all single-model coordinates non-negative, but has determinant `-1` (a reflection that mirrors handedness, flips left/right asymmetry, and reverses clockwise rotation angles). Using `(mx, mz, -my)` preserves right-handed chirality across both single-model and multi-model scene graphs.
- **Populating `*World` voxel-by-voxel via `World.SetBlock`** — Reuses existing public methods directly, but triggers incremental BFS light updates on every placed voxel. Building dense per-chunk slices and constructing paletted chunks in bulk (matching `FromDoc`) keeps multi-model import fast and runs lighting once when needed.

## Consequences

- **Benefits**:
  - Standard single-model and multi-model MagicaVoxel `.vox` files load directly in pure Go into `*voxel.World` (compatible with raycasting, collision, streaming, lighting, and YAML round-trips) or into a ready-to-upload `VoxMesh`.
  - Exact palette colors (`sRGB` and linear `RGBA`) and structured `MATL` PBR/emission/glass properties remain attached via `1..255` `MaterialID` sub-meshes.
  - Strict chunk, DICT, rotation, cycle, and DAG expansion bounds protect against malformed and adversarial inputs, verified by unit tests and `FuzzParseVox`.
- **Costs and known limits**:
  - Legacy deprecated `MATT` chunks (superseded by `MATL` in MagicaVoxel 0.99+) and camera/render-object chunks (`rCAM`, `rOBJ`, `NOTE`, `IMAP`) are skipped rather than decoded.
  - Scene graph instancing writes into one flat integer voxel grid per selected frame rather than preserving separate runtime transform nodes; callers needing per-node runtime transforms can inspect `VoxScene.Transforms`, `Groups`, `Shapes`, and `Models` directly.
