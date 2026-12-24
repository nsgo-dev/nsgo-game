---
title: navbake3d
description: Bake a 3D navigation mesh from a level's triangles.
group: 3D & Real-Time
order: 106
---

`game/pathfind3d/navbake3d` bakes 3D navigation meshes from a level's geometry, so a 3D game no longer authors the convex polygons of a [pathfind3d](pathfind3d.md) `NavMesh` by hand. It reads the level from glTF models, scene files, terrain heightmaps, `GridMap`s and physics colliders, bakes one mesh per agent type, and saves them in a versioned YAML file that a scene names. For a 2D level, [navbake](navbake.md) bakes `pathfind.NavMesh` polygons instead.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
```

## Baking a level

Collect the level's triangles in a `Geometry`, then `Bake` it for each agent type:

```go
var g navbake3d.Geometry
g.AddGLTF(levelModel, math3d.Mat4Identity(), 1)   // a *gltf.Document
g.AddHeightmap(terrain, 1)                        // a *world3d.Heightmap
g.AddPhysicsWorld(physicsWorld, navbake3d.LayerAll) // static physics3d colliders

file, err := navbake3d.Bake(&g, navbake3d.Settings{CellSize: 0.2, CellHeight: 0.1}, []navbake3d.AgentType{
	{Name: "humanoid", Radius: 0.4, Height: 1.8, MaxSlope: 45, MaxClimb: 0.4},
	{Name: "rat", Radius: 0.1, Height: 0.3, MaxClimb: 0.1},
})
if err != nil {
	return err
}
data, err := navbake3d.Encode(file) // write it to levels/level1.navmesh.yaml
```

The bake runs these steps:

1. It rasterizes the triangles into a heightfield of solid spans, columns `CellSize` wide and deep and `CellHeight` tall.
2. It keeps the tops of spans whose triangle is no steeper than the agent's `MaxSlope`, lets the agent step onto a low obstacle within `MaxClimb`, and drops tops at a ledge deeper than `MaxClimb` and tops with less than `Height` of clearance, so nothing is walkable under a ceiling lower than the agent.
3. It links each walkable top to its neighbours an agent can step to and erodes the walkable area by `Radius`, so the mesh keeps the agent's radius from walls and ledges.
4. It partitions the walkable area into monotone regions and drops islands smaller than `MinRegionArea`.
5. It traces each region's outline and simplifies it: edges between two regions keep only the corners where the neighbouring region changes, so both sides share them, and walls stay within `MaxSimplificationError` of the cells and no longer than `MaxEdgeLength`.
6. It triangulates each outline and merges the triangles into convex polygons of at most `MaxVertsPerPoly` vertices.
7. It adds height detail: samples every `DetailSampleDistance`, at least one `CellSize` (a zero takes 1.8 or the cell size when that is larger), along each polygon's edges and inside it, and adds the worst-fitting ones as vertices of the polygon's triangles until the triangles are within `DetailSampleMaxError` of the ground, so polygons follow terrain and stairs.

Stairs whose risers are within `MaxClimb` bake into a ramp through the steps' edges, which the agent climbs; taller steps leave the floors above them unreachable. A bridge with `Height` of clearance under it bakes into a deck and a floor beneath it that are not linked, and a path between them goes round by the stairs or ramp that join them.

A zero field of `Settings` or `AgentType` takes its default (`DefaultCellSize`, `DefaultAgentRadius` and so on), and the baked file records the value used. `BakeMesh` bakes one agent type. Baking the same geometry with the same settings always writes the same bytes, on any CPU architecture, so the file belongs in version control beside its scene and a bake that changes nothing shows no diff. Go lets a compiler fuse a multiply and an add into one rounding, which arm64 does and amd64 does not, so the bake rounds every product explicitly, and a test compares a bake of a reference level with a committed file on Linux x86 and macOS arm64. Geometry the game computes before adding it, such as node transforms from `math3d` or terrain from `world3d`, is outside the bake and can itself differ in a coordinate's last digit between architectures.

### Precision

Walls, floors and the erosion are measured in whole cells, so the mesh keeps the agent's radius from a wall to within one cell, and heights are rounded up to a whole `CellHeight`. A smaller `CellSize` and `MaxSimplificationError` follow the level more closely and take longer to bake; a level of more than `MaxCells` cells is refused, asking for a larger `CellSize`, and so is an agent whose height, climb or radius spans more cells than the heightfield can hold.

## Level geometry

A `Geometry` holds world-space triangles, each on layers a `Settings.LayerMask` selects from; a layer of 0 counts as every layer. Triangles wind counter-clockwise seen from their front, as glTF's and this module's meshes do: a triangle facing up is a floor, and every triangle is solid whatever way it faces.

| Method | Adds |
| --- | --- |
| `AddTriangle`, `AddMesh` | Triangles, or an indexed triangle list at a world matrix; a mirroring matrix flips the winding back |
| `AddPrimitive` | Built-in 3D primitive shapes (`box`, `plane`, `sphere`, `capsule`, `cylinder`) at a world matrix; closed shapes are baked as solids and `plane` as a surface |
| `AddGLTF` | Every mesh of a glTF document's default scene at its node's world transform; strips and fans are expanded, points and lines skipped |
| `AddScene` | Every enabled `scene3d` node outside a disabled node's subtree whose `Layer` shares a bit with the mask, its triangles from a `NodeMesh` (`ColliderMesh` reads a `*scene3d.MeshCollider`) |
| `AddSceneFile` | A [scene file](editor.md): resolves instanced and inherited scenes, skips screen-space layers and dynamic or kinematic `body3d` objects (and their descendants), adds glTF models (respecting `modelNode` and `modelMesh`), built-in `mesh` primitives, and static non-trigger `collider3d` shapes, and extracts every authored `nav_link` off-mesh connection |
| `AddOffMeshLink` | A point-to-point `OffMeshLink` (jump, drop, ladder, or teleport) carried into every baked `Mesh.Links` |
| `AddHeightmap`, `AddTerrainFile` | A `world3d.Heightmap` (or a `*.terrain.yaml` file loaded through `world3d.LoadTerrainFS`), triangulated as its `BuildMesh` does |
| `AddGridMap`, `AddGridMapFile` | The collider boxes of every occupied cell of a `world3d.GridMap` (or a `*.gridmap.yaml` file loaded through `world3d.LoadGridMapFS`) |
| `AddPhysicsWorld` | The static bodies, triangle meshes, heightfields and voxel colliders of a `physics3d.World` whose layers share a bit with the mask; dynamic and kinematic bodies and triggers are left out, as is a voxel collider whose grid does not implement `physics3d.VoxelBoundsGrid`, since its solid voxels cannot be listed |

Triangles are surfaces, so a closed mesh tall enough to stand in is hollow, and its inside floor is baked as an island no path reaches, unless it is smaller than `MinRegionArea`. The collider shapes `AddPhysicsWorld` and `AddGridMap` add, boxes, spheres, capsules and voxels, are filled instead: each column they cross is solid from their lowest to their highest point.

## The navigation mesh file

A scene names its baked file in its `navMesh` field, a path from the project root, and `game navmesh` writes it there. The file holds the settings it was baked with and one mesh per agent type:

```yaml
version: 1
settings:
  cellSize: 0.3
  cellHeight: 0.2
  minRegionArea: 1
  maxEdgeLength: 12
  maxSimplificationError: 0.4
  maxVertsPerPoly: 6
  detailSampleDistance: 1.8
  detailSampleMaxError: 0.2
  layerMask: 4294967295
areas:
  - id: 1
    name: road
    cost: 0.25
meshes:
  - agent:
      name: humanoid
      radius: 0.6
      height: 2
      maxSlope: 45
      maxClimb: 0.9
    vertices:
      - [0, 0, 0]
      - [0, 0, 4]
      - [4, 1, 4]
      - [4, 1, 0]
    polygons:
      - vertices: [0, 1, 2, 3]
        area: 1
        detail:
          - [2, 0.75, 2]
        triangles:
          - [0, 1, 4]
          - [1, 2, 4]
          - [2, 3, 4]
          - [3, 0, 4]
```

| Field | Meaning |
| --- | --- |
| `version` | Schema version, `1` |
| `settings` | The `Settings` the meshes were baked with, every field written |
| `areas` | Optional navigation areas: a unique `id` (0 to 255, 0 the default area) and `name`, a `cost` multiplying travel through the area (0 or omitted is 1), and `excluded: true` to forbid it |
| `meshes[].agent` | The `AgentType` the mesh was baked for, every field written; names are unique. `radius` 0 records a mesh baked without erosion and `maxClimb` 0 one without step-up; `height` and `maxSlope` are positive |
| `meshes[].vertices` | The polygons' corners in world space, `[x, y, z]`, shared between neighbouring polygons |
| `meshes[].polygons[].vertices` | Indices of the polygon's corners in `vertices`, 3 to `maxVertsPerPoly` of them, around the polygon |
| `meshes[].polygons[].area`, `flags` | Optional `pathfind3d.NavArea` ID (0 the default area) and `NavFlags` bits (0 is `NavFlagWalk`) |
| `meshes[].polygons[].detail` | Extra vertices sampled on the polygon's edges and inside it where the ground is uneven |
| `meshes[].polygons[].triangles` | The triangles covering the polygon, counter-clockwise seen from above; index `i` below the polygon's vertex count names its `i`th corner, and index `n + i` names `detail[i]` |
| `meshes[].links` | Optional point-to-point off-mesh links (`id`, `start: [x, y, z]`, `end: [x, y, z]`, `radius`, `bidirectional`, `cost`, `area`, `flags`, `userData`) registered on the `pathfind3d.NavMesh` by `Mesh.NavMesh` |

`Parse` refuses unknown fields, a missing or unsupported version, non-finite coordinates and indices out of range, with the line, field and a fix; `Encode` writes the fixed key order above, and loading then saving a file changes nothing. [File Formats](formats.md#3d-navigation-meshes) lists it with the others.

## Finding paths

Load the scene's file and turn one agent type's mesh into a `pathfind3d.NavMesh`:

```go
file, err := navbake3d.LoadFS(assets, sceneDoc.NavMesh)
if err != nil {
	return err
}
mesh, ok := file.Mesh("humanoid")
if !ok {
	return errors.New("no humanoid navigation mesh")
}
nav := mesh.NavMesh()
path, ok := nav.FindPath(start, goal)
```

`File.NavFilter` returns the `pathfind3d.NavFilter` the file's `areas` describe, and `File.NavMeshSet` and `File.TiledNavMeshSet` install it as the set's `Filter`, so `NavMeshSet.FindPath` and the agents `NavMeshSet.NewAgent` creates without a filter of their own prefer a road at cost 0.25 and never enter an excluded area. With a single mesh, pass it in `NavAgentConfig.Filter` or to `FindPathWithFilter`; for the `path_agent` components of a scene, set it as `BuiltScene.NavFilter3D` beside `NavMesh3D`:

```go
filter := file.NavFilter()
built.NavMesh3D = mesh.NavMesh()
built.NavFilter3D = &filter
```

`Mesh.NavMesh` turns each coarse convex `Polygon` into one `NavPoly` with its area and flags, linked across shared edges, attaching its baked height triangulation as a `pathfind3d.PolyDetail` whenever the surface is non-planar so A\* stays compact while `HeightAt`, `GetPolyHeight`, `MoveAlongSurface`, and `FindPath` follow ramps, stairs, and terrain at the exact baked heights and keep stacked floors apart. Its `VerticalTolerance` is the larger of the agent's height and climb, so `FindPolygon` snaps a point to the surface under or over it within that distance. For dynamic obstacles and chunk streaming, call `Mesh.TiledNavMesh(tileSize)` to build a `*pathfind3d.TiledNavMesh`, or call `navbake3d.BakeTile(g, settings, agent, coord, tileSize, origin)` to voxel-bake a single `*pathfind3d.NavTile` aligned to a `world3d.ChunkCoord` with an erosion border.

## Debug drawing

`DrawDebug` strokes a mesh's polygon outlines and detail triangles onto a `core.Drawing` through a `[0, 1]` depth projection such as `math3d.Perspective` or a render3d camera's, clipped at the near plane; `DebugStyle` sets the colors, line width and how far the lines are lifted off the ground. `Mesh.DebugLines` returns the same segments for a renderer of your own. A release build draws nothing.

```go
navbake3d.DrawDebug(d, viewProj, viewport, mesh, navbake3d.DefaultDebugStyle())
```

## From the command line

```sh
go tool game navmesh scenes/level1.scene.yaml
```

[`game navmesh`](cli.md#navmesh) bakes a scene's static 3D geometry (glTF models, built-in primitives, and static `collider3d` shapes) for every agent type in the `navigation` section of the [project file](project.md) and writes the file the scene's `navMesh` names.

## In the editor

In 3D view mode, the [scene editor](editor.md#3d-navigation-mesh-baking-901) opens the **NavMesh** bake panel (`NavMeshPanelView`) to edit agent radius, height, step height, max slope, voxel cell size/height, and output path, bake the open scene into a deterministic `.navmesh.yaml` file (undoably updating `SceneDoc.NavMesh`), and toggle a live translucent polygon-and-edge overlay over the 3D viewport.

## Changing the level at run time

Every `Add` method returns a `SourceID` naming the triangles and off-mesh links it added. `Remove(id)` takes an object back out and rebuilds the triangle store and the spatial index around it, so the rest of the level bakes exactly as it did before; `Replace(id, build)` removes the source and adds the geometry `build` adds as its replacement, returning the replacement's ID. `TilesAffected(id, settings, agent, tileSize, origin)` returns, sorted, the tile coordinates whose padded `BakeTile` bounds the source's triangles overlap: ask it for a source before `Remove` or `Replace`, ask it for the replacement source after `Replace`, and rebake the union. The padding is the same erosion border `BakeTile` uses, so a triangle just outside a tile still marks the tiles its bake would read.

`NavTileRebaker` queues those tiles, bakes them from a `Geometry` (on worker goroutines, or inside `Update` when `Workers` is 0), and installs each result into a `pathfind3d.TiledNavMesh` with `ReplaceTile` on the `Update` goroutine within a per-call time `Budget`. Tiles are installed in the order `MarkDirty` queued them whatever order the workers finish in, so the same sequence of changes installs the same tiles in the same order on every run.

```go
// A placed building: one source holds its triangles.
id := g.AddMesh(model.Triangles, nil, world, 1)
tiles, err := g.TilesAffected(id, settings, agent, 32, origin)
if err != nil {
	return err
}
rebaker.MarkDirty(tiles...)

// Destroy it again.
tiles, err = g.TilesAffected(id, settings, agent, 32, origin) // before Remove, while the source still exists
if err != nil {
	return err
}
g.Remove(id)
rebaker.MarkDirty(tiles...)
```

`Remove` and `Replace` rebuild the triangle store, which takes time proportional to the level's triangle count, so collect an object's changes and apply them between frames. A tile marked while other bakes are still running reads the triangle slices as they were then; mark every tile a later change touches.

## Tile query for rebakes

`Geometry.TriangleIndicesInBounds` exposes the deterministic sorted candidate query used by `BakeTile`. A rebake scheduler can inspect only geometry intersecting a tile's padded bounds, queue affected tiles, and keep the returned indices isolated from later queries. The index is built as triangles are added in 32-unit XZ cells, so `BakeTile` of one 32 m tile in a level with a million unrelated triangles costs about what the same tile alone costs, including when the tile's own triangles were added after the level, as a rebake does, and when the level is a million triangles of solid colliders; the benchmark gate holds `BenchmarkBakeTileIndexed` to that for the tile's triangles added before and after the unrelated geometry.

## Baking 3D navigation volumes (`NavVolume`)

For flying or underwater navigation that needs a 3D Sparse Voxel Octree instead of a walkable floor mesh, `BakeNavVolume` builds a `*pathfind3d.NavVolume` from `Geometry` triangles matching `layerMask`, and `BakeNavVolumeFromPhysicsWorld` builds directly from a `physics3d.World`'s static boxes (including rotated OBBs), spheres, capsules, convex hulls, cylinders, tapered capsules, tapered cylinders, compound shapes (respecting per-child triggers and layers), triangle meshes, heightfields, and bounded voxel colliders with solid collider interiors filled rather than hollow. When `cfg.Bounds` is empty, bounds are derived automatically from the selected geometry padded by `AgentRadius + VoxelSize`.
