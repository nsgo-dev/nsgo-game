# Agent Note: Tiled tile classes, LDtk tile enum tags and LDtk tile custom data on Tileset

Status: implemented

## Problem

Level designers mark what a tile is (wall, water, ladder, spike) with a Tiled tile class or LDtk tileset enum tags, and attach free-form text with LDtk tile custom data. `pkg/tilemap` parsed the Tiled `class`/`type` attributes into `tiledTile` but never copied them onto `Tileset`, and `ldtkTilesetDef` did not read `enumTags` or `customData` at all, so consumers such as Kiln's `tilemap3d` re-opened and re-parsed the map files themselves (issue #4125).

## Decision

- `Tileset` carries three per-tile maps keyed by 0-based local tile ID: `TileClasses map[uint32]string` (Tiled), `TileTags map[uint32][]string` (LDtk enum value IDs, sorted and deduplicated) and `TileRawData map[uint32]string` (LDtk `customData`, kept as the untyped string LDtk stores).
- `Tilemap.TileClass(gid)`, `Tilemap.TileTags(gid)` and `Tilemap.TileRawData(gid)` read them through `TilesetForGID`, so flip bits are ignored the same way `TileProperties` ignores them.
- `TileTags(gid)` is the one "what kind of tile is this" query: it returns the LDtk tags when a tile has any, otherwise the Tiled class as the only tag. The fallback lives in the accessor, not in `Tileset.TileTags`, so the struct stays a faithful copy of each format and `EncodeTiled` never has to tell a real tag from a derived one. It returns a copy so callers cannot mutate the tileset.
- The Tiled loader (`.tmj`/`.tsj` and `.tmx`/`.tsx`, one code path in `buildTileset`) takes `class` when set and `type` otherwise. Tiled 1.9 wrote tile classes as `class`; Tiled 1.10 renamed it back to `type` on tiles and objects, the same key pre-1.9 files used for tile types.
- `EncodeTiled` writes the class under `type`, matching the `tiledversion` 1.10 it declares and its existing object encoding, and lists a tile that carries nothing but a class.
- The LDtk loader refuses a tile ID outside `0..TileIDMask` in `enumTags[].tileIds` or `customData[].tileId`, an empty `enumValueId` on a tag that names tiles, and two `customData` entries for one tile, each as a `*loaderr.Error` at the offending field. Tags with an empty `tileIds` list (LDtk writes one per enum value) are skipped.

## Alternatives considered

- **LDtk custom data in `TileProperties` under a fixed key such as `"customData"`**: no new field or accessor, and callers already know `TileProperties`. Rejected because it invents a property name that collides with any real Tiled property of that name, and `EncodeTiled` would write it out as a Tiled property of a map that never had one.
- **LDtk custom data in `TileCustomData` as a declared `string` custom data layer**: reuses the typed custom data API (`Tilemap.TileData(gid, name)`). Rejected because that API is schema-driven (declared `CustomDataLayers`, defaults, alternative overrides) and synthesizing a layer declaration for LDtk would leak into `Tilemap.CustomDataLayers()` and the YAML tileset document model. The name `TileRawData` was chosen because `Tilemap.TileData` is already that typed accessor.
- **Copying the Tiled class into `Tileset.TileTags` at load**: one map for callers that read fields directly. Rejected because `EncodeTiled` and any future YAML encoder would then have to distinguish authored tags from derived ones; the accessor fallback gives the single query without duplicating data.

## Consequences

- Games and tools read tile kinds from the loaded `Tilemap` with the loaders' own path resolution and validation; Tiled tile classes survive an `EncodeTiled` round trip.
- `EncodeTiled` does not write `TileTags` or `TileRawData`: Tiled has no counterpart, so an LDtk map re-encoded as Tiled JSON loses them, as it already loses other LDtk-only data.
- The YAML tileset document (`TilesetDoc`) does not carry classes or tags; a tileset built from YAML leaves the three maps empty.
- `nextFirstGID` counts tile IDs in the three new maps toward a tileset's span, like `TileProperties`.
- Tests: `pkg/tilemap/tile_kinds_test.go` covers both Tiled formats, `class`-over-`type` precedence, the encode/decode round trip, LDtk tags and custom data through `LoadLDtk` and `LoadLDtkAll`, and every LDtk refusal; the Tiled and LDtk fuzz targets gain seeds for these fields and the LDtk fuzz check asserts that every tile's tags are a sorted set.
