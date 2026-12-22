# Agent Note: corner terrains, terrain edge extension, occluder physics layers and per-map-layer, multi-polygon tile navigation

Status: implemented

## Problem

Tileset tools (Tiled, LDtk, Kiln) export five cases the version 2 tileset runtime could not hold without loss or duplication (nsgo-dev/nsgo-game#4177): Wang-corner terrains (only `cardinal` and `blob` existed), terrain that should continue past the map's edge (autotiling treated the outside as empty, giving border cells edge tiles), `occluder2d` tilemap shadows from a named physics layer (only the default collision shapes were read), navigation baked from chosen map layers (every tile layer contributed, so a walls layer sharing the floor's tileset added its polygons), and tiles with more than one walkable polygon (`TileNavigationDoc.Polygon` held one).

## Decision

- `TerrainDoc.Mode` accepts `corner` (version 2 only) and maps to the new `AutotileCorner`. Its mask uses the existing diagonal bits `MaskNorthEast`..`MaskNorthWest`; `ComputeMaskCorner` sets a corner when the three other cells sharing that grid corner match, which is the vertex Tiled's corner Wang set paints. Membership stays per cell, so a corner terrain shrinks half a tile inside the painted cells instead of spilling into neighbours that `ApplyAutotile` never touches. `TerrainDocMode` is the one mapping from mode names to `AutotileMode`; the editor uses it too.
- `TerrainDoc.Edge` (`empty` default, `extend`, version 2 only) becomes `AutotileSet.Edge`. `ApplyAutotile`, `ApplyAutotileRect` and `SetAutotile` answer out-of-bounds neighbours with it on bounded layers, and so do the editor's terrain brush, its ghost preview and `AgentAutotile`, so the editor paints what the runtime computes; chunked layers have no edge and ignore it.
- `ReconcileChunkAutotile` reads the touching cell of each diagonal neighbour chunk for corner terrains as it does for blob ones, since a corner mask depends on diagonal cells.
- `TileNavigationDoc` gains `polygons`; `polygon` stays as shorthand and exactly one may be set (the schema no longer marks `polygon` required, validation enforces the rule). Because `pkg/tilemap` is Stable, runtime `TileNavigation` keeps `Polygon` as the first polygon and adds `Extra` for the rest, with `Polygons()` returning all of them and `Flipped` transforming both; hand-built values that set only `Polygon` keep working.
- `occluder2d` gains `physicsLayer` (component version 2), passed to `tileshape.Options.PhysicsLayer` in all three places tilemap occluders are built (`BuildLights2D`, data layers, instances).
- `navbake.FromTilemapLayersOptions(m, TilemapLayersOptions{NavigationLayers, MapLayers})` selects map tile layers by name (unknown names are an error); `FromTilemapLayers` delegates to it. The topmost selected layer whose tile has navigation contributes every polygon of that tile.
- The Tileset Editor offers corner mode. Adding or switching to it raises a version 1 tileset to version 2, and mode switches convert masks (cardinal keeps edges, corner keeps corners, blob adds the edges beside each corner), refusing collisions.

## Schemas

`tools/gameschema` builds the version 1 tileset schema without `edge` and with `mode` limited to `cardinal|blob`, because `ValidateTileset` refuses both in version 1. Scene schemas gain `occluder2d.physicsLayer`.

## Alternatives considered

- **Allowing `corner` and `edge` in version 1 tilesets**: one schema enum and no editor version bump, but older readers would then fail on version 1 files they claim to read; every field added after version 1 is version 2 only, so these follow.
- **Replacing `TileNavigation.Polygon` with `Polygons [][]core.Point`**: the cleanest runtime shape, but an incompatible change to a Stable package that `apidiffcheck` refuses without a deprecation cycle.
- **Vertex-based corner painting like Tiled's `SetTerrain`** (painting a cell also rewrites neighbouring cells' corners): this exists already for Tiled Wang sets; YAML terrains are membership-based and `ApplyAutotile` only rewrites cells of the terrain, so the corner rule is defined over membership and matches Tiled tile-for-mask.

## Consequences

- Corner and edge-extended terrains, light occlusion from physics layers and multi-polygon, per-map-layer navigation load from Kiln and Tiled-style exports without duplicated polygons.
- The asset generator (`pkg/editor/asset_gen_kinds.go`) still lays out only cardinal and blob terrains; a corner layout there is separate work.
