---
title: voxel
description: Chunked voxel worlds with meshing, light and collision.
group: 3D & Real-Time
order: 100
---

`game/voxel` provides chunked 3D voxel worlds for sandbox games: palette + bit-packed cubic chunks, per-voxel sky, scalar, and 12-bit colored RGB block light propagation (0..15 per channel) across chunk borders, greedy face meshing with multi-LOD (2x/4x/8x) downsampling and boundary skirts into [render3d](render3d.md) buffers, non-cube block shapes (slabs, stairs, cross-quad foliage, fractional fluids, and custom sub-voxel boxes/quads) with per-voxel state/orientation metadata, cross-chunk neighbor culling and ambient occlusion, minimal dirty-chunk tracking on edit, 3D DDA voxel raycasting, direct solid-block collision for [physics3d](physics3d.md) bodies and characters (plus an axis-separated AABB move-and-slide character mover), and deterministic versioned YAML saves.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/voxel"
```

## Blocks and registry

Register block types in a `Registry` to configure transparency, solidity, `MaterialID` sub-mesh grouping, `Emissive` scalar or `EmissiveRGB` colored block light (`0..15` per channel), `LightOpacity` attenuation (`0..15`), and `Shape` (`ShapeCube`, `ShapeSlab`, `ShapeStair`, `ShapeCross`, `ShapeFluid`, or `ShapeCustom` with `ShapeBoxes`/`ShapeQuads`). Block ID `0` (`voxel.Air`) is reserved for empty space; unregistered non-zero IDs default to opaque full cubes (`LightOpacity: 15`), solid, non-emissive, and `MaterialID: 0`:

```go
reg := voxel.NewRegistry()
stone := reg.MustRegister(voxel.BlockDef{Name: "stone", MaterialID: 0})
grass := reg.MustRegister(voxel.BlockDef{Name: "grass", MaterialID: 1})
glass := reg.MustRegister(voxel.BlockDef{Name: "glass", Transparent: true, MaterialID: 2})
water := reg.MustRegister(voxel.BlockDef{Name: "water", Transparent: true, NonSolid: true, LightOpacity: 2, Shape: voxel.ShapeFluid, MaterialID: 3})
torch := reg.MustRegister(voxel.BlockDef{Name: "torch", Transparent: true, NonSolid: true, Emissive: 14, MaterialID: 4})
ruby := reg.MustRegister(voxel.BlockDef{Name: "ruby_lamp", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{15, 2, 2}, MaterialID: 5})
slab := reg.MustRegister(voxel.BlockDef{Name: "stone_slab", Shape: voxel.ShapeSlab, MaterialID: 0})
stair := reg.MustRegister(voxel.BlockDef{Name: "oak_stair", Shape: voxel.ShapeStair, MaterialID: 1})
flower := reg.MustRegister(voxel.BlockDef{Name: "flower", Shape: voxel.ShapeCross, Transparent: true, NonSolid: true, MaterialID: 6})
```

Face culling follows standard opaque/transparent and shape rules:
- Opaque full cubes emit faces toward `Air`, transparent blocks, and non-cube blocks (slabs, stairs, cross-quad foliage, fluids, and custom shapes never cull adjacent opaque cube faces).
- Transparent cubes emit faces toward `Air` and *different* transparent block IDs, culling faces pressed against opaque full cubes or identical transparent neighbors.
- Per-voxel orientation and metadata (`Facing`, `BlockHalf`, and `FluidLevel`) are stored via `World.SetBlockWithState` / `World.SetState` and read via `World.GetState` / `Chunk.GetState`.

## Sky and block light propagation

Each voxel stores 4-bit sky light, 4-bit scalar block light, and (allocated lazily when colored emitters are present) 12-bit RGB block light (`0..15` per channel):

- **Sky light**: unobstructed columns directly exposed to the sky carry level `15` straight down through `Air` and zero-opacity transparent blocks (such as glass). Hitting a light-attenuating block (`LightOpacity > 0`, or an opaque full cube with effective opacity `15`) shadows the column below, and sky light diffuses horizontally and vertically from brighter neighbors by `max(1, LightOpacity)` per voxel.
- **Scalar and colored RGB block light**: blocks with `Emissive > 0` seed scalar block light tinted globally by `LightStyle.BlockColor`; blocks with non-zero `EmissiveRGB` propagate independent 4-bit R, G, and B channels across chunk borders and blend smoothly into `ChunkMesh.BlockLightRGB` and `ChunkMesh.Colors` via `CombineLightColorRGB`.

`World.SetBlock` updates all light channels incrementally using flood-fill addition and removal BFS across chunk borders—matching `World.RecomputeLight()` identically while marking only chunks whose mesh geometry or border lighting actually changed as dirty. Query light levels at any world coordinate with `w.SkyLight(pos)`, `w.BlockLight(pos)`, `w.BlockLightRGB(pos)`, or `w.Light(pos)` (or locally on a chunk via `ch.SkyLight`, `ch.BlockLight`, `ch.BlockLightRGB`, `ch.Light`).

## Chunked worlds, palette storage, and dirty tracking

Create a `World` with a power-of-two `ChunkSize` (`4` to `64`, default `16` for 16×16×16 chunks) and a world-space `VoxelSize` (default `1`). Chunks transparently compress their block grids using a dynamic palette and bit-packed `uint64` storage (`0`-bit uniform chunks, `1`/`2`/`4`/`8`-bit palette modes, and `16`-bit direct mode), reducing RAM for uniform and low-variety `64^3` chunks by more than 8×. Call `ch.Compact()` to tighten bit width after bulk removals, and inspect storage with `ch.MemoryBytes()`, `ch.PaletteLen()`, and `ch.BitsPerBlock()`:

```go
w, err := voxel.NewWorld(voxel.WorldConfig{
	ChunkSize: 16,
	VoxelSize: 1,
	Registry:  reg,
})
if err != nil {
	return err
}

w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 31, Y: 3, Z: 31}, stone)
w.SetBlock(voxel.BlockCoord{X: 8, Y: 4, Z: 8}, grass)
```

`SetBlock` marks the edited block's chunk dirty, and marks adjacent existing chunks dirty only when the edit changes neighbor face visibility, cross-chunk ambient occlusion, or cross-chunk sky/block lighting. Replacing one opaque non-emissive block with another never dirties neighboring chunks.

Call `w.PruneEmptyChunks()` after remeshing if you want to release chunks that have been emptied back to all `Air` (non-default light passing through a pruned chunk is preserved).

## Streaming chunks in and out

For endless or chunk-streamed worlds (for example paired with `world3d.ChunkStreamer`), insert generated chunks in bulk rather than block-by-block through `SetBlock`, and remove out-of-range chunks to release their memory:

```go
// Synchronous bulk insert (pass a full vertical column in one call so vertical
// sky light is traced once across the column):
if err := w.SetChunks(columnChunks...); err != nil {
	return err
}

// Off-world pre-lighting on a worker goroutine (safe concurrently as long as
// reg is not modified concurrently), followed by seam-only stitching on the
// main thread:
prepared, err := voxel.PrepareChunks(w.ChunkSize(), reg, columnChunks...)
if err != nil {
	return err
}
if err := w.InsertPreparedChunks(prepared); err != nil {
	return err
}

// Unload a column beyond the view distance, freeing block and light buffers
// (including cached air light) and marking neighbors dirty to remesh borders:
w.RemoveChunks(oldColumnCoords...)
```

- `SetChunk` / `SetChunks` and `PrepareChunks` accept dense `ChunkSize^3` `[]BlockID` grids in `(y, z, x)` order (`index = (y*N + z)*N + x`); a `nil` or empty slice represents all `Air` (removing any existing chunk at that coordinate without allocating an empty chunk, exactly like `RemoveChunks`).
- `InsertPreparedChunks` takes ownership of `PreparedChunks` buffers with no extra copy and stitches sky and block light only across boundaries with existing chunks, producing lighting identical to loading the same chunks at once through `FromDoc`.
- `RemoveChunk` / `RemoveChunks` deletes the chunks from the world, releases their block and light slices (and cleans up dependent air-light caches), updates neighbor lighting, marks affected neighbor chunks dirty, and wakes sleeping `physics3d` bodies attached through `w.Collider()`.
- A removed coordinate stays dirty, so the next `RemeshDirty` returns an `Empty()` mesh for it and a mesh cache kept only from `RemeshDirty` output releases it, the same as when `SetBlock` empties a chunk.
- A `*Chunk` obtained from `w.Chunk(cc)` is detached once `SetChunks` replaces or removes `cc` or `RemoveChunks` unloads it: `Size()` becomes 0, `Empty()` reports true, and its accessors return `Air` and zero light. Call `w.Chunk(cc)` again after a batch rather than keeping the old pointer.

## Greedy meshing

Keep a reusable `Mesher` to avoid temporary buffer allocations across frames. `RemeshDirty` meshes only dirty chunks in deterministic `CompareChunkCoords` order and clears their dirty flags:

```go
mesher := voxel.NewMesher()
opts := voxel.MeshOptions{
	AmbientOcclusion: true, // per-vertex AO in ChunkMesh.AO + diagonal flip
	Lighting:         true, // per-vertex SkyLight, BlockLight, and linear RGBA Colors
	SmoothLighting:   true, // 4-voxel smooth corner interpolation across chunk borders
	UVMode:           voxel.UVWorld,
}

for _, cm := range mesher.RemeshDirty(w, opts) {
	if cm.Empty() {
		releaseChunkGPU(cm.Coord)
		continue
	}
	// cm.Mesh is a CCW mesh3d.Mesh, the same type as render3d.Mesh, ready for render3d.UploadMesh.
	// cm.VertexColors() returns its linear RGBA light+AO vertex colors (nil without Lighting or AO).
	colored := render3d.ColoredMesh{
		Positions: cm.Mesh.Positions,
		Normals:   cm.Mesh.Normals,
		UVs:       cm.Mesh.UVs,
		Colors:    cm.VertexColors(),
		Indices:   cm.Mesh.Indices,
	}
	// cm.SubMeshes partitions cm.Mesh.Indices by BlockDef.MaterialID.
	uploadChunkGPU(cm.Coord, cm.Origin, colored, cm.SubMeshes)
}
```

Key options in `MeshOptions`:
- `AmbientOcclusion`: computes per-vertex AO levels (`0..3`) in `ChunkMesh.AO` (convert with `AOFactor`) across chunk boundaries, flips quad diagonals to avoid interpolation seams, and merges faces only when all four AO corners match.
- `Lighting` / `SmoothLighting` / `LightStyle`: populates per-vertex `ChunkMesh.SkyLight` (`0..15`), `ChunkMesh.BlockLight` (`0..15`), `ChunkMesh.BlockLightRGB` (`[3]uint8`), and linear RGBA `ChunkMesh.Colors` (combining `LightFactor` of sky, scalar block, and colored RGB block light with `AOFactor` when AO is enabled). Greedy meshing merges faces only when lighting matches so there are no chunk-border seams. Build a `render3d.ColoredMesh` from `cm.Mesh` and `cm.VertexColors()`, as above, for `render3d.UploadColoredMesh` (compatible with `render3d.NewUnlitPipeline` and `render3d.NewMaterialPipeline` with `VertexColors: true`).
- `LODLevel` / `SkirtDepth` / `DisableSkirts`: selects 1x/2x/4x/8x downsampled distant chunk meshing (`LODLevel` `0..3`, stride via `LODStep`). Downsampling picks the majority opaque block with deterministic lowest-ID tie-breaking (skipping air), preserves boundary faces unless the neighbor patch is fully opaque, and emits vertical boundary skirts (`SkirtDepth` defaults to `LODStep(LODLevel) * VoxelSize`) to eliminate T-junction cracks against adjacent LOD 0 chunks.
- `WorldSpace`: emits vertices offset by `ChunkMesh.Origin` instead of chunk-local `[0, ChunkSize*VoxelSize]`.
- `UVMode`: `UVWorld` (default) scales UVs by merged quad width and height for seamless texture tiling; `UVUnit` assigns `[0, 1]` per quad.
- `DisableGreedy` / `IgnoreNeighbors`: disable greedy rectangle merging or cross-chunk culling/lighting for debugging or comparisons.

## Voxel raycasting and editing

Use `World.Raycast` (3D Amanatides & Woo DDA traversal) to pick blocks and place neighbors against the struck face:

```go
if hit, ok := w.Raycast(ray, 64); ok {
	// Break the struck block:
	// w.SetBlock(hit.Block, voxel.Air)

	// Or place a new block on the struck face:
	w.SetBlock(hit.Adjacent, stone)
}
```

By default `Raycast` skips `NonSolid` blocks (such as water); pass `RaycastOptions{IncludeNonSolid: true}` to `RaycastWith` to hit any non-air voxel.

## Voxel collision and character movement

Use `w.Collider()` (or `voxel.NewCollider(w)`) to attach a voxel world directly to [physics3d](physics3d.md) without generating or rebuilding a triangle mesh:

```go
phys := physics3d.NewWorld()
phys.AddVoxelCollider(w.Collider())

crate := phys.AddBody(physics3d.NewDynamicBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
	physics3d.Vec3{X: 4.5, Y: 8.0, Z: 4.5},
	1.0,
))

cc := physics3d.NewCharacterController(physics3d.Vec3{X: 1.5, Y: 4.0, Z: 1.5}, 0.3, 1.8)
cc.StepHeight = w.VoxelSize() + 0.05
```

- **Zero rebuild on edit**: overlap, raycast, and sweep queries read `World.IsSolid` directly (skipping `Air` and `NonSolid` blocks such as water), so `SetBlock` and `Clear` take effect immediately and automatically wake sleeping dynamic bodies near edited voxels so resting crates fall when their support block is removed.
- **No internal seam snagging**: occluded faces shared between adjacent solid blocks are filtered out so sliding boxes, spheres, capsules, and `CharacterController` glide smoothly across flat voxel floors and step up single-block ledges.

For games that only need simple box characters against voxel terrain without a full `physics3d.World`, use `MoveAndSlideAABB` or `CharacterMover`:

```go
mover := voxel.NewCharacterMover(math3d.Vec3{X: 1.5, Y: 4.0, Z: 1.5}, 0.3, 1.8)
mover.StepHeight = w.VoxelSize()
res := mover.Move(w, math3d.Vec3{X: 4.0}, dt) // axis-separated Y -> X -> Z sweep + 1-block step-up
_ = res
```

## Materials and block colors

A world file can say what its blocks look like. `materials` names the [resource](resources.md) material file each `materialId` draws with, by a path relative to the world file (Kiln writes `<world>.materials/<id>.material.yaml`); once a world lists materials, every palette block's `materialId` must be among them. A block's `color` (an opaque CSS color in sRGB) is multiplied into `ChunkMesh.Colors`, with or without `Lighting`, so blocks of many colors share one material and one draw call; give such materials `vertexColors: true`. With `Lighting`, the block color multiplies the vertex's light, so colored `emissiveRGB` light falls on colored blocks as it would on painted surfaces.

```yaml
materials:
  - id: 0
    path: hill.materials/0.material.yaml
palette:
  - id: 1
    name: moss
    color: '#5f8a3c'
  - id: 2
    name: lantern
    transparent: true
    emissiveRGB: [15, 10, 6]
```

`voxel.LoadFS` loads a world from a file system and refuses one whose material files are missing; resolve each path with `voxel.ResolveMaterialPath` and draw `ChunkMesh.SubMeshes` with the material of their `MaterialID`. `game check` reports a material path that names no file, or a material file that does not load, at the line that names it.

```go
const world = "levels/hill.voxel.yaml"
w, _, err := voxel.LoadFS(fsys, world)
if err != nil {
	return err
}
lib := resource.NewLibrary(fsys)
materials := make(map[uint32]*resource.Material)
for _, m := range w.Materials() {
	mat, err := lib.Material(voxel.ResolveMaterialPath(world, m.Path))
	if err != nil {
		return err
	}
	materials[m.ID] = mat
}
```

## Saving and loading YAML

Worlds serialize to deterministic, versioned YAML text with run-length encoded chunks (`"id*count"` or `"id"` in `(y, z, x)` order), sorted palette entries, and sorted chunk coordinates. Unknown YAML fields and trailing documents are refused, and errors are returned as `*loaderr.Error` values with file, line, column, field path, and fix hints:

```go
data, err := voxel.SaveYAML(w, "Overworld")
if err != nil {
	return err
}

loaded, name, err := voxel.LoadYAML(data)
if err != nil {
	return err
}
_ = name
// Every loaded chunk starts dirty so RemeshDirty builds initial meshes:
initialMeshes := mesher.RemeshDirty(loaded, opts)
_ = initialMeshes
```

Saved files start with the schema comment `# yaml-language-server: $schema=https://nsgo.games/schemas/voxel.v1.json`; see [Schemas for YAML files](schemas.md).

## Loading MagicaVoxel (.vox)

Load standard MagicaVoxel `.vox` files (versions `150` and `200`) directly in pure Go with `ParseVox`, `LoadVox`, `LoadVoxFS`, `LoadVoxWorld`, or `LoadVoxWorldFS`. The parser supports `PACK`, `SIZE`, `XYZI`, custom `RGBA` palettes (falling back to the official default MagicaVoxel 256-color palette when omitted), `MATL` materials (`_diffuse`, `_metal`, `_glass`, `_emit`, `_blend`, `_media`), and multi-model scene graph chunks (`nTRN`, `nGRP`, `nSHP`, `LAYR`) with integer rotations (`_r`), translations (`_t`), hidden nodes/layers, and animation frames (`_f`).

MagicaVoxel's right-handed Z-up coordinates convert automatically to engine right-handed Y-up space (`(x, y, z) -> (x, z, -y)`), registering one `BlockDef` per used palette index (`1..255`) with `BlockID == colorIndex`, `MaterialID == uint32(colorIndex)`, glass transparency, and emissive RGB block light:

```go
scene, err := voxel.ParseVox(voxData)
if err != nil {
	return err
}

voxWorld, err := scene.World()
if err != nil {
	return err
}
_ = voxWorld

// Build a single combined world-space greedy mesh with per-vertex sRGB and linear
// RGBA palette colors plus per-palette-index SubMeshes for rendering or glTF export:
voxMesh, err := scene.GreedyMesh(voxel.MeshOptions{AmbientOcclusion: true})
if err != nil {
	return err
}
_ = voxMesh
```
