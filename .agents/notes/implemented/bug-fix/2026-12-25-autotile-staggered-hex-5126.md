# Agent Note: terrains follow the staggering of the map

Status: implemented

## Problem

Autotiling took the cells above, below and beside a cell in the grid as its neighbors on every map. On staggered and hexagonal maps those are not the cells that share a side with it, so terrains painted with the wrong tiles (#5126).

## Decision

`Tilemap.AutotileNeighbors` gives the eight cells for the map's projection and `Tilemap.AutotileMask` computes a mask from them. Every map operation and the editor's terrain tools use these two; `ComputeMask4`, `ComputeMask8` and `ComputeMaskCorner` stay as helpers for plain grids.

The pairing is that of `getSurroundingPoints` in Tiled's `wangfiller.cpp`: a tile's north side meets the cell to its upper right, as on isometric maps. Tiled treats hexagonal maps the same way, so two of a hexagon's six sides count as corners there.

The corner cells lie two rows or columns away, so `ApplyAutotileRect` reads, and `ReconcileChunkAutotile` updates, a band two cells wide on these maps.

## Alternatives considered

### Six-sided masks for hexagons

They would fit the shape, but Tiled's Wang sets have no such mask, so tilesets authored there would not work.

## Consequences

- Layers already painted on such maps keep their tiles until the terrain is applied again.
- `ReconcileChunkAutotile` touches diagonal chunks on these maps for cardinal terrains too.
