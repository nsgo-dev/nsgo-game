# Agent Note: one public list of a map's layers in stacking order

Status: implemented

## Problem

A `Tilemap` keeps tile, image, object and IntGrid layers in separate lists. The order across them was private and left IntGrid layers out, so a tool that builds geometry from the stack could not tell a height grid under the ground from one above it (#5130).

## Decision

`Tilemap.LayerStack` returns `LayerRef`s (kind and index) for all four lists, bottom first. IntGrid layers now have entries in the private `layerOrder` that drawing and Tiled encoding already walk; both ignore kinds they do not draw.

An LDtk IntGrid layer with auto-layer tiles is two layers here, its values and its tiles, so it gives two adjacent entries, values first.

## Alternatives considered

### An `Order` field on `IntGridLayer`

The other lists have no such field, so an index alone would refer to a stack no caller can see, and it would go stale when a caller edits the lists.

## Consequences

- `LayerStack` skips entries whose layer is gone and appends layers added after loading, as `VisitLayers` does.
- Encoding to Tiled still drops IntGrid layers; Tiled has no equivalent.
