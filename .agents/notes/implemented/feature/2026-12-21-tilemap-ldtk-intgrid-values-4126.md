# Agent Note: Keep LDtk IntGrid values and definitions on Tilemap

Status: implemented

## Problem

`buildLDtkLevel` in `pkg/tilemap/ldtk.go` turned every IntGrid layer into cell flags only (#4126): each non-zero `intGridCsv` value went through `resolveLDtkIntGridFlag` and was ORed into the map's cell flags, and the value, its identifier, its group, and its color were dropped. Values that resolved to flag 0 left no trace. IntGrid is LDtk's main way to paint level semantics (height bands, biome or material IDs, water depth), most of which are not collision, so games and tools had to re-parse the `.ldtk` file to read them.

## Decision

The LDtk loaders keep every IntGrid layer as data beside the unchanged flag mapping:

- `Tilemap.IntGrids []IntGridLayer` holds one entry per IntGrid layer instance, appended in the same bottom-to-top order as `Tilemap.Layers`. `IntGridLayer` carries `Name`, `Width`, `Height`, `GridSize`, `OffsetX`, `OffsetY`, row-major `Values []int32` padded with 0 to `Width*Height`, and `Defs map[int32]IntGridValueDef` (`Identifier`, `Group`, `Color`), nil when the project has no layer definition for the instance.
- The layer keeps its own grid: `Width`, `Height`, and `GridSize` come from the layer instance (`__cWid`, `__cHei`, `__gridSize`), not from the map's tile grid, so a half-size IntGrid layer reads correctly through `IntGridLayer` even while #4119 still places its flags on the map grid.
- `Tilemap.IntGrid(name)`, `Tilemap.IntGridAt(layer, col, row)`, `IntGridLayer.At`, and `IntGridLayer.Value(identifier)` read the data; `At` and `Value` accept a nil layer, so `m.IntGrid("x").Value("Deep")` never panics. `Value` matches identifiers case-sensitively, as LDtk does, and picks the smallest value when a malformed project repeats an identifier, so the result does not depend on map iteration order.
- Each layer instance gets its own copy of the definition map, so editing one level's `Defs` never reaches another layer or level loaded from the same project.
- `intGridCsv` and `intGridValues[].value` decode as `int32`, so a value outside that range is a JSON type error located at the offending element, and a non-empty value color that is not `#RRGGBB` is refused at `defs.layers[i].intGridValues[j].color`.
- Every IntGrid value grid counts against the per-load dense budget `maxLDtkTotalTiles` from [bounded LDtk layer dimensions](../bug-fix/2026-11-27-tilemap-ldtk-layer-bounds.md), one buffer per IntGrid layer on top of any auto-layer tile stack.

## Alternatives considered

### Store values sparsely (map from cell to value)

Strongest argument: an IntGrid layer is often mostly empty, and a map would not need the dense budget at all. Rejected because the issue asks for `Values []int32`, LDtk itself stores `intGridCsv` densely, generation and gameplay code scan whole grids, and a dense slice keeps `At` constant time without hashing.

### Leave IntGrid values outside the dense budget

Strongest argument: projects near the 64 Mi cell limit that loaded before would keep loading. Rejected because an IntGrid layer without `autoLayerTiles` now allocates `__cWid*__cHei` int32 values, so a small crafted file with many empty 4096x4096 IntGrid layers would allocate gigabytes, which is exactly what the budget exists to stop.

### Put IntGrid data on `LevelWorld` levels instead of `Tilemap`

Strongest argument: the data is LDtk specific. Rejected because `LoadLDtk` and `LoadLDtkAll` return bare `*Tilemap` values, and `WorldLevel.Load` already builds a `*Tilemap`, so a `Tilemap` field reaches every LDtk entry point with one implementation.

## Consequences

- Games read IntGrid semantics (`m.IntGridAt("Water", col, row)`, `m.IntGrid("Water").Defs[v].Identifier`) without re-parsing the project, including values mapped to no `TileFlags`; collision flags and `LDtkOptions` behave as before.
- A level's dense budget now also counts IntGrid value grids, so a project whose eager `LoadLDtkAll` load sat just under 64 Mi cells may need `LoadLDtkWorld` instead.
- IntGrid values outside int32 and malformed value colors, which loaded before, are now load errors.

## Verification

- `pkg/tilemap/ldtk_test.go`: `TestLoadLDtkKeepsIntGridValuesAndDefinitions` loads an 8 px IntGrid layer on a 16 px project with values 1..3, identifiers, and a group mapped to no flag, plus an undefined layer, and checks values, padding, own grid size and offset, definitions, identifier lookup, unchanged flags, per-level `Defs` copies, and `LoadLDtkAllWith` and `LoadLDtkWorldWith`. `TestLoadLDtkMalformedLayerBoundsAndOverflow` adds the IntGrid value budget, the out-of-range value, and the bad color.
- `pkg/tilemap/ldtk_fuzz_test.go`: `FuzzLoadLDtk` asserts `len(Values) == Width*Height` and counts IntGrid cells against the per-load budget.
- `pkg/tilemap/example_test.go`: `ExampleTilemap_IntGridAt` reads water depth values that set no flags.
