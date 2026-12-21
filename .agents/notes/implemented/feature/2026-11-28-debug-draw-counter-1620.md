# Agent Note: automatic draw call and batch-break counters

Status: implemented

## Problem

`gamedebug.Overlay` and MCP's `game_perf_readout` could display `DrawStats`, but every number had to be tracked by hand in game code. None of the 2D drawing packages (`pkg/sprite`, `pkg/tilemap`, `pkg/particles`, `pkg/scene`) recorded how many draw calls they submitted or why consecutive sprites or tiles left the single-call `DrawAtlas` path (such as mirrored sprites, tinted coins, opacity changes, or tileset switches), so no example or template fed `DrawStats` and batching regressions stayed invisible.

## Decision

Keep `sprite.DrawCounter` in the Stable `pkg/sprite` package as the single concrete counter type and re-export it in `pkg/tooling/gamedebug` as the type alias `type DrawCounter = sprite.DrawCounter`.

- **Counter API and break reasons**: `DrawCounter` tracks `AtlasCalls`, `AtlasSprites`, `MeshCalls`, `MeshSprites` (DrawVertices runs of mesh-frame sprites, see [sprite atlas polygon meshes and rotated frames](2026-12-21-sprite-atlas-polygon-rotated-4122.md)), `SingleCalls`, `LayerCalls`, and `Reasons` (`map[string]int` pre-sized to hold all 9 `Break*` constants without rehashing after `Reset()`). Methods `Atlas(n)`, `Mesh(n)`, `Single(reason)`, `Layer()`, `Break(reason)`, `Reset()`, `DrawCalls()`, `Sprites()`, and `Batches()` are split across `//go:build !release` and `//go:build release` files so `-tags release` compiles every recording hook in `sprite`, `tilemap`, `particles`, and `scene` to empty inlineable no-ops without requiring build tags in game code.
- **Zero-copy propagation across 2D packages**: `sprite.Batch.Stats`, `tilemap.Tilemap.Stats`, `tilemap.YSortDrawer.Stats`, `particles.Emitter.Stats` (propagating to child sub-emitters without their own `Stats`), and `scene.Scene.Stats` (propagating temporarily to child tilemaps, batches, and Y-sorted tiles without clobbering items that carry their own `Stats`) all accept `*sprite.DrawCounter`. Draw methods only add to the counter; callers call `Reset()` once per frame before drawing so multiple scenes, batches, and emitters can share one counter cleanly.
- **Overlay and MCP readouts**: `gamedebug.Options.DrawCounter` supplies live summary counts (`Overlay.DrawStats()`) and a second amber `breaks: mirror 50, lone 3` line sorted by descending count (hidden when zero breaks occurred), plus `Overlay.DrawCounter()` and `Overlay.DrawBreaks()` accessors. `DrawStats` remains a comparable struct (no map field added) to preserve API compatibility. `mcp.Config.DrawCounter` (falling back to `Overlay.DrawCounter()`) exposes `draw_calls`, `sprites`, `batches`, and `draw_breaks` through `game_perf_readout`, and `game_perf_reset` resets the counter.
- **Sample games**: Starburst and Cave Run attach a `gamedebug.DrawCounter` in development builds (reset once per canvas draw, compiled out under `-tags release`).

## Alternatives considered

- **Define `DrawCounter` in `pkg/tooling/gamedebug` and import it from `sprite`/`tilemap`/`scene`**: Rejected because `pkg/sprite`, `pkg/tilemap`, and `pkg/scene` are Stable packages and the stability policy (`TestStabilityTable`) forbids Stable packages from importing Experimental packages like `pkg/tooling/gamedebug` (and `gamedebug` already imports `sprite`, which would also create an import cycle). Defining the type in Stable `pkg/sprite` and aliasing `gamedebug.DrawCounter = sprite.DrawCounter` satisfies the import graph with zero conversions and zero overhead.
- **Add a `Breaks map[string]int` field directly to `gamedebug.DrawStats`**: Rejected because `DrawStats` is currently a comparable Go struct (`==` / `!=` used by callers and tests); adding a map field would make `DrawStats` non-comparable and break API compatibility. Exposing `Overlay.DrawCounter()` and `Overlay.DrawBreaks()` preserves comparability while still surfacing full break counts to the HUD and MCP.
- **Reset `DrawCounter` inside `Overlay.WrapLoop`'s wrapped `Loop.Draw`**: Rejected because NSGo apps trigger reactive signals in `Loop.Draw` and perform actual `core.Drawing` later inside `core.Canvas.Draw`; resetting in `Loop.Draw` would wipe the prior frame's counts before `Canvas.Draw` runs. Calling `counter.Reset()` at the start of `Canvas.Draw` keeps settled frame counts visible to the overlay and MCP between frames.
- **Always-on counters without `-tags release` stripping**: Rejected because release builds must not pay for diagnostic branches or link break-reason classification code.

## Consequences

- **Benefits**: Any 2D game using `sprite`, `tilemap`, `particles`, or `scene` gets automatic draw-call totals and batch-break diagnostics in both the F3 overlay and MCP `game_perf_readout` by sharing one `DrawCounter`, with zero steady-state allocations per frame and zero cost under `-tags release`.
- **Costs**: Callers must call `counter.Reset()` once at the start of each frame's canvas draw so counts do not accumulate across frames. `sprite.DrawCounter` keeps its exported struct fields in release builds so callers referencing `DrawCounter` compile without build tags, while all recording methods and hooks are compiled to no-ops.
