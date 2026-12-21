---
title: world3d
description: Terrain, grid maps, foliage and CSG solids.
group: 3D & Real-Time
order: 99
---

`game/world3d` provides 3D world-building primitives built on [math3d](math3d.md): heightmap terrain, modular 3D mesh `GridMap`s, procedural scattered foliage with frustum/distance culling, and floating-origin chunk streaming. [pathfind3d](pathfind3d.md) builds 3D navigation meshes and agents on its chunk coordinates.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/world3d"
```

## Heightmap terrain (`Heightmap`)

Load a 16-bit (or 8-bit) grayscale PNG heightmap (`LoadHeightmapGray`, `DecodeHeightmapPNG`) or create one with `NewHeightmap`, then sample bilinear heights and normals, carve per-cell holes (`SetHole`, `IsHole`, `HasHoles`, `SetHoleMask`, `HoleMask`, `ClearHoles`, `ApplyHoleMaskImage`, `EncodeHeightmapHolesPNG`) for cave entrances and tunnels, raycast against triangles, build chunked `TerrainMesh` geometry, and write back lossless 16-bit grayscale PNGs (`ToGray16`, `EncodePNG`, `EncodeHeightmapPNG`) without 8-bit slope banding. `hm.Collider()` bridges directly to a matching `physics3d.HeightfieldCollider` (same anti-diagonal quad split and hole bitset), and `hm.SyncColliderRegion(hf, c0, r0, c1, r1)` updates heights, holes, bounds, and sleeping bodies in place:

```go
hm := world3d.LoadHeightmapGray(grayImg, 2.0, 40.0)

y, ok := hm.HeightAt(player.X, player.Z)
normal := hm.NormalAt(player.X, player.Z)
hit, hitOK := hm.Raycast(ray, 500)

// Build a 32x32 cell mesh chunk for GPU upload:
chunkMesh := hm.BuildMesh(0, 0, 32, 32)
// Or bridge directly to a physics3d.HeightfieldCollider:
hfCollider := hm.Collider()
_, _, _, _, _, _ = y, ok, normal, hit, chunkMesh, hfCollider
_ = hitOK
```

## Terrain level of detail (`TerrainLOD`)

Large terrains can contain tens of millions of triangles at full resolution. `TerrainLOD` partitions a `Heightmap` into chunks (default 64×64 cells), selects per-chunk power-of-two vertex strides (`1, 2, 4, ...`) from camera-to-AABB distance with hysteresis, applies bias from the game-wide [quality](quality.md) preset (`TerrainLODBiasFor`), culls chunk AABBs against the camera frustum, and caches crack-free stitched `TerrainMesh` geometry per chunk:

```go
terrain := world3d.NewTerrainLOD(hm, world3d.TerrainLODConfig{
	ChunkCells: 64,
	Hysteresis: 0.10, // 10% deadband around each LOD threshold
	LODBias:    world3d.TerrainLODBiasFor(sel.Level()),
})

// Each frame (or use UpdateWithOrigin with a *FloatingOrigin):
visibleChunks := terrain.Update(camPos, &frustum)
for _, ch := range visibleChunks {
	if ch.Changed {
		uploadChunkMesh(ch.Coord, ch.Mesh, ch.Revision)
	}
	drawTerrainChunk(ch.Coord, ch.Transform)
}
```

- **Crack-free seams & terrain holes**: whenever a chunk borders a coarser neighbor along North, South, West, or East, `BuildMeshLOD` re-triangulates that border strip to connect directly to the neighbor's coarse edge vertices, avoiding both height cracks and T-junctions at every LOD pair (including partial heightmap border chunks and chunks containing or bordering carved hole cells).
- **Quality presets**: call `terrain.SetQualityLevel(level)` (or `terrain.SetLODBias(bias)`) when the player's quality tier changes. `TerrainLODBiasFor` returns `+1.0` for `quality.Low`, `+0.5` for `quality.Medium`, and `0.0` for `quality.High`, scaling distance thresholds by `2^(-bias)`.
- **Floating origin & streaming**: set `WorldOrigin` and call `UpdateWithOrigin(camLocal, &frustumLocal, origin)` so LOD distances stay invariant in `float64` world space across rebases while returned `Bounds` and `Transform` track local space without rebuilding cached meshes. Set `StreamManaged: true` and hook `SetChunkActive` to `ChunkStreamerConfig.OnLoad` / `OnUnload` (with `ChunkSize: terrain.ChunkWorldSize()`) to stream chunks on demand.
- **Direct meshing**: `hm.BuildMeshLOD(col, row, cols, rows, lod, neighbors)` and `hm.ChunkBounds(col, row, cols, rows)` are read-only and safe to call directly from background streaming workers.
- **Scene-file rendering**: to render a `*.terrain.yaml` directly in a scene without hand-writing a chunk loop, place a 3D scene object with `terrain: worlds/island.terrain.yaml` (version 4) and render it through [`scenemodel.Build` and `scenemodel.Renderer`](scene3d.md#terrain-objects), which drive `TerrainLOD`, `render3d.GPUTerrainMaterial`, and `FoliageField` instancing automatically and support live chunk, splat, hole, and attached physics collider invalidation (`Terrain.SetHole`, `Terrain.InvalidateWorldRect`, `Terrain.SetSplatMaps`).

## Terrain material layers and splat maps (`TerrainSplatMap`, `TerrainDoc`)

Blend up to 8 PBR material layers across a heightmap using 1 or 2 RGBA weight (splat) maps (channels R, G, B, A of map 0 drive layers 0..3; map 1 drives layers 4..7), author the layers in a versioned YAML terrain definition (`*.terrain.yaml`), query the surface underfoot for gameplay via `Heightmap.LayerAt(x, z)`, and render the terrain with [render3d](render3d.md)'s `TerrainMaterial` / `GPUTerrainMaterial`:

```go
doc, err := world3d.ParseTerrain(yamlBytes) // strict version 1 YAML (EncodeTerrain writes canonical form)
if err != nil {
	return err
}

splat, err := world3d.LoadTerrainSplatMap(doc.LayerInfos(), splatImg0) // pass splatImg0, splatImg1 for 5..8 layers
if err != nil {
	return err
}
splat.HeightBlendContrast = doc.HeightBlendContrast
hm.Splat = splat

// Zero-allocation gameplay query for footsteps, particles, and traction:
sample, inBounds := hm.LayerAt(player.X, player.Z)
playFootstep(sample.Name, sample.Dominant, sample.Weight(sample.Dominant))
_ = inBounds
```

- **Bilinear sampling & clamping**: `TerrainSplatMap.SampleUV` and `Heightmap.LayerAt` use texel-center bilinear filtering with edge clamping, matching GPU linear clamp-to-edge splat sampling. Outside the heightmap footprint, `Heightmap.LayerAt` returns `ok = false` alongside the clamped edge sample.
- **Height-based blending**: attach per-layer grayscale height maps (`LoadTerrainHeightLayer`) and set `HeightBlendContrast` in `(0, 1]` to sharpen layer transitions (such as rock protruding through dirt) using the same algebraic `BlendTerrainWeights` formula as `render3d`'s terrain shader.
- **Text definition**: `ParseTerrain` / `EncodeTerrain` read and write version 1 YAML (`https://nsgo.games/schemas/terrain.v1.json`) declaring `size` (`[cols, rows]`), `heightmap` (16-bit grayscale PNG), optional `holeMap` (grayscale PNG mask where brightness > 127 marks carved hole cells, sized `(cols-1)x(rows-1)` or `cols x rows`), `cellSize`, `heightScale`, `origin`, `chunkSize` (default `64` cells per LOD chunk), either packed RGBA `splatMaps` or per-layer grayscale `weightMap` PNGs (`PackLayerWeightMaps`, `LoadTerrainSplatMapFromWeights`), `heightBlendContrast`, `triplanar`, `macro` (distance macro UV blending and optional macro color/normal variation maps), 1–8 `layers` (each with optional `material` resource path, `weightMap`, `uvScale`, `stochastic`, `stochasticScale`, `macroUVScale`, PBR maps/factors, and `heightBias`), and optional embedded `foliage` scatter layers with grayscale `densityMap` PNGs (`DensityMap.EncodePNG`, `Heightmap.FoliageDensityAt`, `TerrainDoc.ScatterFoliage`). Unknown fields, duplicate layer names, unsafe `holeMap` paths or oversized images, mixing `splatMaps` with per-layer `weightMap` paths, size mismatches, and mismatched splat-map counts are refused with `*loaderr.Error`. Call `doc.BuildHeightmap(imgs)` / `doc.BuildLOD(hm)` (or `world3d.LoadTerrainFS(fsys, path)`) to build the runtime `*Heightmap`, attached `*TerrainSplatMap`, attached foliage density maps, and `*TerrainLOD` directly from YAML. `game check` validates every `*.terrain.yaml` file and its referenced heightmap, splat/weight maps, material resources, layer textures, and foliage meshes and density maps.
- **Procedural auto-splat (`GenerateAutoSplatMap`)**: derive a deterministic, normalized 1–8 layer `*TerrainSplatMap` (every texel summing strictly to `1.0`) directly from a `*Heightmap` using `[]AutoSplatRule` constraints over world elevation, slope angle, compass aspect, discrete Laplacian curvature (positive convex ridges, negative concave basins), and seeded 2D value fBm noise.
- **Spline road/river/trail stamping (`StampSpline`)**: conform `Heightmap.Heights` along any `math3d.Curve3D` (`SplineHeightConform`, `SplineHeightCutOnly`, `SplineHeightFillOnly`, or `SplineHeightNone`) with smooth C1 shoulder falloff, paint a target splat layer in `*TerrainSplatMap` while preserving normalized weight sums, clear attached `Heightmap.FoliageDensity` layers along the corridor, and return the tight dirty `TerrainWorldRect` ready for `Terrain.InvalidateWorldRect`.

## Modular 3D `GridMap`

Place reusable 3D mesh tiles on an integer `GridCoord{X, Y, Z}` lattice with 24 axis-aligned cube rotations plus their 24 mirror images (orientations 24 to 47 negate the tile's local X before rotating; `GridOrientationMat4`, `RotateGridOrientation`, `MirrorGridOrientation`, `FindGridOrientation`), fast collision box extraction, chunk-culled raycasting (chunks are sorted along the ray and the occupied cells of each are tested), cell enumeration (`EachCell`), sorted library inspection (`MeshLibrary.Items`), and frustum-culled instanced batches. `LoadMeshLibraryFromGLTF` reads both `.gltf` JSON and binary `.glb` mesh libraries. Each top-level node becomes one tile named after it, merged with its child nodes as `MeshTileDef.Parts` placed by their node transforms; the top node's rotation and scale apply but its translation, which only lays the kit out in the authoring file, does not. `BuildInstances` emits one instance per part, and mirrored instances have a negative determinant, so renderers flip their winding:

```go
lib, err := world3d.LoadMeshLibraryFromGLTF(gltfBytes) // or world3d.NewMeshLibrary()
if err != nil {
	return err
}
grid := world3d.NewGridMap(math3d.Vec3{X: 2, Y: 2, Z: 2}, lib)
floorDef, _ := lib.ByName("stone_floor")
grid.FillBox(world3d.GridCoord{X: 0, Y: 0, Z: 0}, world3d.GridCoord{X: 15, Y: 0, Z: 15}, floorDef.ID, 0)

batches = grid.BuildInstances(&frustum, batches[:0])
colliders := grid.CollisionBoxesIn(playerAABB)
hit, ok := grid.Raycast(ray, 100)
_, _, _, _ = batches, colliders, hit, ok
```

To populate a [`physics3d.World`](physics3d.md) from a `GridMap`'s `ColliderBoxes`, call `grid.AddCollidersToWorld(world, opts)` (or `grid.BuildStaticBodies(opts)` / `grid.MergedColliderBoxes()`). Adjacent aligned cell boxes are greedily merged along X, then Z, then Y via `physics3d.MergeBoxes`, cutting static body counts and removing internal cell seams while producing identical collision outcomes (set `GridColliderOptions{DisableMerge: true}` to emit one body per cell box).

Grid maps can also be authored and saved as version 1 YAML (`*.gridmap.yaml`, schema `https://nsgo.games/schemas/gridmap.v1.json`) with `origin`, `cellSize`, `meshLibrary`, non-overlapping filled box runs (`boxes`), and individual cells (`cells`), all written in canonical `(y, z, x)` order:

```go
grid, doc, err := world3d.LoadGridMapFS(projectFS, "levels/dungeon.gridmap.yaml")
if err != nil {
	return err
}
exported, err := grid.ToDoc(doc.Name, doc.MeshLibrary)
if err != nil {
	return err
}
yamlBytes, err := world3d.EncodeGridMap(exported) // deterministic, refuses unknown fields on ParseGridMap
_, _ = exported, yamlBytes
```

`game check` validates every `*.gridmap.yaml` file (and every scene object `gridMap` reference), checks that its `meshLibrary` exists and loads (`.gltf` or `.glb`), and verifies that every `boxes[*].tile` and `cells[*].tile` name exists in that library. Scene objects can attach a `.gridmap.yaml` file via `gridMap` for automatic instancing in [scenemodel](scenemodel.md) and interactive painting in the [3D editor](editor.md#3d-gridmap-painting-899).

## Procedural foliage culling (`FoliageField`)

Deterministically scatter grass, rocks, or trees across a `Heightmap` constrained by slope, height, and an optional `DensityMap`, then collect frustum- and distance-culled instances scaled by a `QualityProfile`:

```go
field := world3d.Scatter(hm, world3d.FoliageLayer{
	Name:            "grass",
	MeshID:          grassMeshID,
	MaterialID:      grassMatID,
	Density:         1.5,
	MinScale:        0.8,
	MaxScale:        1.3,
	AlignToNormal:   0.6,
	MaxSlopeDeg:     new(float32(35)),
	BaseMaxDistance: 80,
	Seed:            42,
}, hm.Bounds())

quality := world3d.DefaultQualityProfile(world3d.QualityHigh)
visible = field.CollectVisible(camPos, frustum, quality, visible[:0])
```

Foliage layers can also be authored in version 1 YAML (`*.foliage.yaml`, schema `https://nsgo.games/schemas/foliage.v1.json`) specifying each layer's `mesh`, optional `material` and `densityMap`, either `density` (instances/m²) or `spacing` (average distance in meters, where `density = 1 / spacing²`), scale range (`minScale`, `maxScale`), `alignToNormal`, slope limits (`minSlopeDeg`, `maxSlopeDeg`), height limits (`minHeight`, `maxHeight`), `baseMaxDistance`, `boundingRadius`, `seed`, optional `wind` (`direction`, `speed`, `strength`, `gustFrequency`, `gustScale`, `gustStrength`, `heightExponent`, `maxHeight`), optional `interactiveBend` (`radius`, `stiffness`, `strength`), and optional `castShadows` (defaults to `true`). An omitted slope or height limit leaves that end open, and an explicit `0` is a real bound, so `maxHeight: 0` keeps only ground at or below sea level and `maxSlopeDeg: 0` only flat ground; `FoliageLayer` holds the limits as `*float32` with the same meaning:

```go
foliageDoc, err := world3d.LoadFoliageFS(projectFS, "terrain/meadow.foliage.yaml")
if err != nil {
	return err
}
fields, err := foliageDoc.ScatterAll(hm, hm.Bounds(), world3d.FoliageBuildOptions{
	ResolveMesh:     resolveMeshID,
	ResolveMaterial: resolveMaterialID,
	FS:              projectFS,
})
```

`ParseFoliage` refuses unknown fields and contradictory settings (such as setting both `density` and `spacing`), `EncodeFoliage` writes deterministic canonical YAML, and `game check` validates every `*.foliage.yaml` file and its referenced terrain, meshes, materials, and density map images.

`world3d.QualityLevelFor(level)` maps a game-wide [quality](quality.md) level to the foliage tier of the same name, so `DefaultQualityProfile(QualityLevelFor(sel.Level()))` follows the player's preset. `QualityUltra` stays an explicit choice above every preset.

Each returned `FoliageInstance` provides its world `Transform`, a smooth distance `Fade` factor in `[0, 1]`, and a deterministic wind `Phase` offset in `[0, 2π)` derived from world XZ coordinates. Set `FoliageLayer.BoundingRadius` to the radius of a sphere around the mesh pivot that encloses the mesh at scale 1: culling and the draw distance then use each instance's scaled sphere and measure from its nearest point, so large trees stay visible while any part of them is in range. Without it, culling assumes a unit-radius mesh and distances are measured from the pivot.

`Heightmap.Raycast` walks only the cells under the ray and never scans the whole height grid.

## Floating-origin chunk streaming

Prevent `float32` jitter far from the world origin with `FloatingOrigin` (`WorldPos64` in `float64`) and load/unload surrounding world chunks asynchronously with `ChunkStreamer[T]`:

```go
origin := world3d.NewFloatingOrigin(512) // rebase when player exceeds 512m from local origin
streamer := world3d.NewChunkStreamer(world3d.ChunkStreamerConfig[*ChunkData]{
	ChunkSize:               64,
	LoadRadius:              3,
	UnloadRadius:            5,
	MaxIntegrationsPerFrame: 2,
	Workers:                 2,
	Loader:                  loadChunkAsync,
	OnLoad:                  attachChunk,
	OnUnload:                releaseChunk,
})
defer streamer.Close()

// Each frame:
if rebased, shift := origin.Update(playerLocalPos); rebased {
	rebaseSceneObjects(shift) // shift Mat4 transforms with world3d.RebaseMat4(m, shift)
	playerLocalPos = playerLocalPos.Add(shift) // the player moves with everything else
}
streamer.Update(origin.LocalToWorld(playerLocalPos))
```

For multiple focal points (such as a player plus a teleport destination), call `ChunkStreamer.UpdateSources([]world3d.ChunkSource{{Pos: playerPos, Priority: 10}, {Pos: portalPos, Priority: 5, RadiusScale: 0.5}})` (or `UpdateSourcesWithBudget` with a per-call read cap and optional `Filter` predicate). Chunks load in deterministic order (source priority, then distance to nearest source, then chunk coordinate) and stay retained while inside `UnloadRadius` of any source. `sceneformat.Streamer` reuses `ChunkStreamer` per partition grid to stream partitioned 2D (`plane: xy`) and 3D (`plane: xz`) scenes.

For end-to-end rebasing across subsystems when `origin.Update` triggers a shift, attach the shared `*FloatingOrigin` to `scenemodel.Renderer` (`SetFloatingOrigin`, which evaluates `TerrainLOD.UpdateWithOrigin` without rebuilding cached chunk meshes) and `sceneformat.Streamer` (`StreamerConfig.FloatingOrigin` or `SetFloatingOrigin`, which rebases newly committed and already-committed world-space partition cells while leaving `SpaceScreen` HUD layers untouched). Call `renderer.RebaseOrigin(scene, shift)` (or `scene.ShiftOrigin(shift)`; call `bvh.ShiftOrigin(shift)` only on standalone `scene3d.BVH` instances, never on `scene.BVH()` after `scene.ShiftOrigin`), `camera.ShiftOrigin(shift)`, `physicsWorld.ShiftOrigin(shift)` (which preserves sleeping rigid-body stacks, shifts point-gravity areas, world-anchored joints, static mesh/heightfield/voxel colliders, broadphase bounds, and cached contacts in place, alongside `CharacterController.ShiftOrigin` and `Ragdoll.ShiftOrigin`), and `streamer.ShiftOrigin(shift)` immediately after `origin.Update` and before `streamer.Update` (`streamer.Update` auto-syncs an attached `FloatingOrigin` if `ShiftOrigin` was not called first). Local-space 3D particle emitters follow their shifted nodes automatically; world-space emitters (`particles.SpaceWorld`) are caller-managed across rebases.

## CSG blockouts (`world3d/csg`)

`github.com/nsgo-dev/nsgo-game/pkg/world3d/csg` implements pure-Go BSP constructive solid geometry (`OpUnion`, `OpIntersection`, `OpSubtract`) on closed manifold meshes in `float64`, with T-junction healing for watertight output, per-face material IDs, generated normals and UVs, `physics3d.TriMeshCollider` baking, and deterministic `.glb` export (`EncodeGLB`):

```go
shell, _ := csg.Box(math3d.Vec3{X: 10, Y: 4, Z: 8})
hollow, _ := csg.Box(math3d.Vec3{X: 9.6, Y: 3.8, Z: 7.6})
door, _ := csg.Box(math3d.Vec3{X: 1, Y: 2.2, Z: 1})
door = door.Transform(math3d.Translate(math3d.Vec3{X: 4.8, Y: -0.8, Z: 0}))

room, err := shell.Subtract(hollow)
if err == nil {
	room, err = room.Subtract(door)
}
res := room.ToMesh() // mesh3d.Mesh + per-triangle MaterialIDs + res.SubMeshes()
collider := room.Collider() // *physics3d.TriMeshCollider
_, _, _ = err, res, collider
```

Shape generators include `Box`, `RoundedBox`, `Sphere`, `Cylinder`, `Cone`, `CylinderCone`, `Capsule`, `Torus`, arbitrary meshes (`FromMesh`, which keeps the mesh's `LinearColors` through every boolean, interpolating them where faces are split, so `ToMesh` returns `LinearColors`, opaque white on faces from uncolored solids, whenever a color other than opaque white went in), `Polygon` extrusion (`PolygonDepth` along Z, `PolygonSpin` lathe around Y with `SpinDegrees` and `SpinSides`, and `PolygonPath` swept along any `math3d.Curve3D` with `Interval`, `PathRotationPath` / `PathRotationPathFollow` / `PathRotationPolygon`, and `Joined` closed loops), `Tube` (a round cross-section of `Radius` and `Segments` swept along a `Path` the same way with smooth radial normals), and `Text` (extruded glyph outlines from any TrueType or OpenType font; `DefaultFont` returns Go Regular).

In scene files, a combiner sets `csg: {collision: true, collisionLayer, collisionMask}` and no `shape`, and combines its CSG children (`shape: box|sphere|cylinder|cone|capsule|plane|torus|polygon|tube|mesh|text`, or nested combiners, each with its own transform and optional `material`) in order: the first CSG child starts the result, and each later one is applied to it with its own `op` (`union`, `intersection` or `subtract`, default `union`). `op` therefore has no effect on the first CSG child of a combiner, nor on a combiner that is not inside another combiner, and `game check` reports a value other than `union` in either place with file and line:

```yaml
- id: room
  csg: {collision: true}
  children:
    - {id: walls, csg: {shape: box, size: [10, 4, 8], shell: {thickness: 0.2}}, material: materials/plaster.material.yaml}
    - {id: door, csg: {shape: box, size: [1, 2.2, 1], op: subtract}, x: 4.8, y: -0.7, posZ: 0}
```

A `cylinder` or `cone` takes `radius` as its bottom radius and an optional `topRadius` for its top (`CylinderCone`), so `csg: {shape: cylinder, radius: 1, topRadius: 0.5, height: 2}` is a frustum and `csg: {shape: cone, radius: 0, topRadius: 1, height: 2}` an upside-down cone; without `topRadius` a cylinder stays straight and a cone closes to a point, and the two radii must not both be 0.

A `box` takes an optional `bevel`, the radius its 12 edges and 8 corners are rounded with (`RoundedBox`), and `bevelSegments`, the number of segments across each rounded edge: `csg: {shape: box, size: [1, 1, 1], bevel: 0.15, bevelSegments: 4}` is a rounded cube. `bevelSegments` 0 or omitted uses 4, values above 8 are clamped to 8 so the box stays within the boolean polygon budget, and `bevelSegments: 1` gives a flat 45-degree chamfer (6 faces, 12 chamfer strips and 8 corner triangles). `bevel` must be finite, non-negative and less than half of every `size` component; 0 or omitted keeps the sharp box exactly as before. The rounded box is one closed convex solid with smooth normals on its curved parts, so it works as an operand of every `op`. `bevel` and `bevelSegments` on any other shape, `plane` included, or on a combiner are errors that `sceneformat.Validate`, `Parse` and `game check` report at the field.

A `tube` sweeps a round cross-section of `radius` along the `path3d` object its `path` names (`csg.Tube`): a pipe, cable, rope or handrail. `segments` sets the sides around it (24 by default), and `interval`, `rotation` and `joined` work as for a `polygon` in `mode: path`. Each side vertex gets the radial normal of its sweep frame, so the tube shades round instead of faceted; it has a flat cap at each end unless `joined`. `radius` and `path` are required, and the polygon, box, cylinder and torus fields (`points`, `mode`, `depth`, `spinDegrees`, `spinSides`, `size`, `height`, `topRadius`, `tubeRadius`) are refused on a tube. Use a `polygon` in `mode: path` for a cross-section that is not round.

```yaml
- id: route
  path3d:
    points:
      - {p: [-2, 0, 0], out: [1, 1.5, 0]}
      - {p: [0, 0.5, -1], in: [-1, 0, 0.5], out: [1, 0, -0.5]}
      - {p: [2, 0, 0], in: [-1, 1.5, 0]}
- id: pipe
  csg: {shape: tube, path: route, radius: 0.15, segments: 24, interval: 0.05}
```

A `box`, `sphere`, `cylinder`, `cone` or `capsule` primitive can be hollowed with `shell: {thickness, open}` (`Solid.ConvexShell` in code), so a cup, pipe or room needs no second, smaller copy subtracted from it: the inner solid is the primitive with every face moved inward by `thickness` along its normal, so the wall is `thickness` thick everywhere, the sloped side of a cone or frustum included, and its inner faces take the primitive's material. `open` lists the caps to remove, `top` (+Y) and/or `bottom` (-Y); it is valid on a box, cylinder or cone whose end has a positive radius, not on a sphere or capsule. The shelled primitive works on its own and inside a combiner with any `op`, and `collision: true` and `go tool game bake csg` use the hollow mesh:

```yaml
- id: cup
  csg: {shape: cylinder, radius: 0.5, height: 1, segments: 48, shell: {thickness: 0.05, open: [top]}}
```

`game check` reports, with file and line, a `shell` on a `plane`, `torus`, `polygon` or `mesh` at `csg.shell`; a `thickness` that is not finite and positive, or not below half of each box size, a sphere's or capsule's radius, or a cylinder's radius and half its height (its whole height with one cap open), at `csg.shell.thickness`; and an unknown or repeated `open` entry, one on a sphere or capsule, or one at a cone's pointed end, at that entry. A thickness that leaves no inner solid in a cone or tapered cylinder is found while building and reported by `scenemodel.Build` and `scenemodel.BakeCSG` at `csg.shell.thickness`.

Root CSG objects (a standalone primitive or the top combiner) accept `shading: auto|flat|smooth` and an optional `smoothAngle` in degrees in `(0, 180]` (default `30`, used by `smooth`). `auto` (the default) keeps each shape's built-in normals and produces identical meshes, cache keys and baked GLBs to omitting `shading`; `flat` assigns every triangle its face normal with unshared vertices; `smooth` welds positions and averages area-weighted face normals within `smoothAngle` degrees, splitting vertices at sharper creases while keeping UV seams and per-triangle material IDs intact. Setting `shading` or `smoothAngle` on a non-root CSG node inside a combiner fails `sceneformat.Validate` and `game check` with a field-path error. In Go, call `Result.Shade(mode, angleDeg)` (`ShadingAuto`, `ShadingFlat`, `ShadingSmooth`) on `Solid.ToMesh()`.

An object's `csg` is its only geometry: a CSG combiner or primitive cannot also set `mesh`, `model`, `gridMap` or `terrain`, and the scene fails to load with an error at the object's `csg` field naming both (keep one, or move the other geometry to a child object).

`scenemodel.Build` evaluates each CSG combiner once and caches its mesh by a SHA-256 hash of the document subtree, including the positions, triangles, normals, texture coordinates and `COLOR_0` vertex colors of each `csg.mesh` file, so unchanged CSG is not rebuilt. A `csg.mesh` file keeps the `TEXCOORD_0` of each triangle primitive that has one, and box-projects the faces of each primitive that has none, each face taking its positions on the axis plane its normal is closest to, so a texture maps across it instead of sampling one texel; these faces get the same UVs as in a file without `TEXCOORD_0`. `csg.FromMeshPartialUVs` does the same for a `mesh3d.Mesh` whose UVs only some vertices have. Setting `collision: true` records a world-space `*physics3d.TriMeshCollider` in `Built.CSGColliders`, baked at the node's pose when `Build` finishes (`Built.RefreshCSGColliders` rebakes the ones whose node has moved since; register all of them at their current pose with `Built.AddCSGCollidersToWorld`). A primitive outside a combiner is valid and is evaluated on its own as a root CSG object (its `op` is ignored), so a single blockout box needs no one-child `union`; `game check`, `sceneformat.Validate` and `scenemodel.Build` all accept it. `game check` validates `csg.mesh` files and `csg.path` references to `Path3D` objects, and `go tool game bake csg <scene.yaml> <object>` writes the combined mesh as a `.glb` (preserving materials, `extras.collider` metadata and, for materials with `vertexColors: true`, the vertex colors a `csg.mesh` operand brings in as `COLOR_0`) and replaces the CSG subtree with a `model:` object.

A CSG root (a combiner or primitive that is not inside a combiner) may set `subdivide: {levels: 1..3}` to smooth its combined mesh with Loop subdivision, so a box minus a box becomes a soft-edged bowl. The drawn mesh and the baked `.glb` are subdivided (the `.glb` keeps its `extras.collider` on that one mesh), while the collider in `Built.CSGColliders` keeps the unsubdivided result. A CSG child that sets `subdivide` is refused at its `subdivide` field.

A polygon's `points` must form a simple outline: at least three finite points (consecutive repeats count once) with non-zero area, no edge crossing or touching another, and at most 2048 points; with `mode: spin`, every point must have X >= 0 and at least one X > 0, since the outline is revolved around the Y axis. A `polygon` also accepts optional `holes` (`Polygon.Holes` in code), a list of inner outlines in the same XY plane cut out in `depth`, `spin` and `path` modes alike, so washers, frames, letters and hollow pipes need no subtracted copy. Each hole must be a simple outline of at least three distinct finite points with non-zero area lying strictly inside `points` without crossing or touching `points` or another hole, no hole may lie inside another, and the total points across `points` and all `holes` must stay within 2048 (in `mode: spin`, X >= 0 holds automatically for holes because they lie inside `points`). Hole wall normals face into the hole and each hole's side wall UVs run along its own perimeter; caps are triangulated with the holes cut out. `sceneformat.Validate`, and so `Parse` and `game check`, report a broken rule at `csg.points` (or `csg.points.<i>`), `csg.holes.<h>` (or `csg.holes.<h>.<i>`), or `csg.holes` when `holes` is set on a shape other than `polygon`, each with its line; `csg.ValidatePolygon` and `csg.ValidatePolygonHoles` apply the same rules in code (with `PolygonPointError.Hole` set to `-1` for the outline and the hole index for a hole point). A CSG error that only evaluation finds, such as a failed combine, a `csg.path` that does not name a `Path3D` or a `csg.mesh` that does not load, comes back from `scenemodel.Build` and `scenemodel.BakeCSG` as a `*sceneformat.FieldError` whose `Path` leads to the failing object's `csg` field (or its `op`, `path`, `mesh` or `shell.thickness`), so a tool can point at the line.

```yaml
- id: washer
  csg:
    shape: polygon
    mode: depth
    depth: 0.3
    points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
    holes:
      - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
- id: pipeRoute
  path3d:
    points:
      - {p: [0.5, 0, 0]}
      - {p: [2.5, 0, -1], in: [-0.8, 0, 0]}
- id: pipe
  csg:
    shape: polygon
    mode: path
    path: pipeRoute
    points: [[-0.3, -0.3], [0.3, -0.3], [0.3, 0.3], [-0.3, 0.3]]
    holes:
      - [[-0.2, -0.2], [-0.2, 0.2], [0.2, 0.2], [0.2, -0.2]]
```

`shape: text` extrudes a string into solid letters that take light, cast shadows, get a collider from `collision: true` and can be subtracted to engrave a plaque:

```yaml
- id: plaque
  csg: {}
  children:
    - {id: slab, csg: {shape: box, size: [3, 1, 0.4]}}
    - id: engraving
      posZ: 0.2
      csg: {op: subtract, shape: text, text: "42", fontSize: 0.7, depth: 0.2, align: center}
```

`text` is the string, with `\n` starting a new line; `fontSize` is the em height in world units and `depth` the extrusion along Z, centred on the object; `align` is `left` (default), `center` or `right`, and places each line relative to the object's origin, which is on the first line's baseline; `lineSpacing` is the distance between baselines in world units, 0 using the font's line height; `segments` is how many straight steps each curve of an outline is flattened into (default 4, at most 16). `font` names a project `.ttf` or `.otf` file, read through a `scenemodel.BytesResolver` such as `scenemodel.Assets`; without it the text uses Go Regular, which ships with the engine. Letters keep their holes (the counter of an O or a B) and the font's kerning. `sceneformat.Validate` reports empty `text`, a `fontSize` or `depth` that is not positive, a negative or non-finite `lineSpacing`, an unknown `align` and a `font` that is not a project-relative `.ttf` or `.otf` path at that field; `game check` also reports a `font` file that is missing or does not parse, and a character the font has no glyph for at `csg.text`, which `scenemodel.Build` would refuse. Editing the text, any of these fields or the font file rebuilds the cached mesh, and `game mv` rewrites `csg.font` when the font moves. Each letter is a closed solid of its own, and the CSG engine welds vertices closer than 0.0001 world units, so very small text can lose details finer than that: Go Regular stays watertight from a `fontSize` of 0.5 up. With `csg.Text` in code, `Build` returns `ErrInvalidInput` (a `*csg.TextRuneError` for a missing glyph) and `ErrComplexityLimit` for text that flattens to more than 65,536 outline points.

### Runtime slicing and Voronoi fracturing

`csg.SliceMesh` and `csg.SliceResult` split any closed `mesh3d.Mesh` or multi-material `csg.Result` along an arbitrary `math3d.Plane` (`Normal·p + D = 0`) into watertight `front` and `back` halves in `float64`. Straddling triangles interpolate positions, normals, UVs, and linear vertex colors; cut cross-sections stitch oriented boundary loops, classify outer outlines and holes (supporting hollow or multi-component meshes), bridge holes, and ear-clip in `float64` with planar UVs (`CapUVScale` or normalized `[0, 1]`) and a configurable `InteriorMaterialID`. `csg.FractureVoronoi` and `csg.FractureVoronoiResult` partition a closed mesh against each Voronoi cell's bisecting half-spaces (with `csg.GenerateVoronoiSites` for deterministic seeded site placement inside an AABB), returning watertight `FractureShard` pieces centered around their volume centroid `Offset` (or kept in world space with `KeepWorldSpace`) together with exact `Volume`, `Bounds`, `MaterialIDs`, and `SiteIndex`.

### SVG contour and shape loading

`csg.LoadSVG`, `csg.LoadSVGBytes`, `csg.LoadSVGFS`, and `csg.ParseSVGPath` load pure-Go `.svg` vector graphics into extrudable 2D `SVGShape` and `SVGContour` outlines with resolved `FillColor`, `FillOpacity`, `FillRule` (`SVGFillNonZero` / `SVGFillEvenOdd`), and `LinearFillColor()`. The loader supports the full `<path d="...">` command grammar (`M/L/H/V/C/S/Q/T/A/Z` in absolute and relative forms, implicit repetitions, compact arc flags, and packed scientific/decimal numbers), basic shapes (`<rect>` with sharp or rounded corners, `<circle>`, `<ellipse>`, `<polygon>`, `<polyline>`), nested `<g transform="...">` affine matrices (`translate`, `scale`, `rotate`, `skewX`, `skewY`, `matrix`, preserving winding across reflections), inherited presentation attributes and inline `style`, adaptive de Casteljau curve flattening to `SVGOptions.CurveTolerance` (with Y flipped from SVG Y-down to 3D Y-up by default unless `KeepYDown` is set), and automatic outer-contour plus multi-level hole/island nesting for both `nonzero` and `evenodd` fill rules. Each `SVGContour` and `SVGShape` bridges directly into `csg.Polygon` extrusion (`.Polygon()`, `.Extrude(depth)`), flat XY `mesh3d.Mesh` triangulation (`.ShapeMesh()`), or multi-material batch extrusion (`csg.ExtrudeSVGShapes`). Malformed XML, `<!ENTITY>` declarations, deep nesting, non-finite coordinates, and excessive element or vertex counts are rejected with `ErrInvalidInput` or `ErrComplexityLimit`.

## Feeding instanced rendering

`FoliageField.CollectVisible` and `GridMap.BuildInstances` return grouped transforms. Pass each group to a `render3d.InstanceBuffer` and draw the matching `GPUMesh` once. Foliage's `Fade` belongs in the instance custom `vec4`, so a material can fade distant copies without a per-object uniform update.

### Distant octahedral impostor tier

Configure `ImpostorEnabled`, `ImpostorStartDistance`, `ImpostorMaxDistance`, `ImpostorCrossFadeWidth`, and `ImpostorFadeStartRatio` on `FoliageLayer` and call `FoliageField.CollectVisibleTiers` to split visible foliage into near full-3D `FoliageInstance` transforms and distant `FoliageImpostorInstance` records in a single allocation-free chunk traversal. Across the cross-fade band, full-3D instances fade out while matching impostor instances fade in with `CrossFadeIn: true` for hole-free complementary Bayer dithering (`scenemodel.TerrainFoliage.BakeImpostor` and `scenemodel.Renderer` render the distant tier in one instanced draw call per foliage layer).

### Hand-placed foliage instances

A foliage layer may include `instances`, each with `position: [x, z]`, optional `yaw` and `scale`. `FoliageLayer.ExplicitInstances` resolves those landmarks against the terrain height independently of the procedural seed, so changing density or seed does not move a placed tree. `position` is world X and Z, `yaw` is in radians about +Y, and `scale` defaults to 1; a non-finite value or a negative scale fails validation. `Scatter` and `FoliageField`'s culling do not include these instances yet, so a game draws the `ExplicitInstances` result itself.

## Crowd velocity handoff

`NavAgent.DesiredVelocity` and `NavAgent.StepWithVelocity` provide the deterministic handoff needed by ORCA or another crowd solver. `NavAgentGroup.StepWithVelocities` applies externally selected velocities in stable group order with the same replan budget and stagger as `Step`, while preserving each agent's corridor and surface movement.

## Obstacle tile queries

`TiledNavMesh.ObstacleTiles` returns a stable copy of the sorted tiles affected by a dynamic obstacle. Crowd and corridor systems can queue only those tiles after an obstacle update without inspecting internal mesh state.
