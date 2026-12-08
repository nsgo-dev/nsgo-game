# Agent Note: Move the software 2D rasterizers into pkg/softraster

Status: implemented

## Problem

The deterministic CPU rasterizers for `core.Drawing` could only be reached through `mcp.RenderRGBA` / `mcp.RenderPNG` or `gametest.RenderOps`. `pkg/mcp` pulls in the MCP server's dependency tree and `pkg/gametest` imports `testing`, so a production command line that renders 2D scenes (Kiln, a headless renderer for agents) had to pick one of the two or copy the code, and it also copied two private helpers: `sceneformat.sceneDocHas3D` and `storecapture.renderBuiltScenePNG` (nsgo-dev/nsgo-game#3655).

The two rasterizers are not one implementation. `mcp`'s draws `Clip`, Bezier curves and arcs, blends source-over only and counts what it skips (text, ellipses, round rectangles, gradients, vertices, dashes, shadows, other composite modes, URI and offscreen images); `gametest`'s draws round rectangles, ellipses, bitmap text, vertices, offscreen drawings, dashes, shadows and `CompositeLighter`, but ignores `Clip` and curves. The same drawing gives different pixels through each, and both have goldens recorded against their own output.

## Decision

`pkg/softraster` holds both rasterizers, moved verbatim, and depends only on the standard library and `nsgo/core`:

- `Rasterize(d, w, h, bg) (*image.RGBA, Skipped)` and `RenderRGBA(d, w, h, bg) (*image.RGBA, error)` (with the `MaxSide` / `MaxPixels` limits `mcp` already enforced) are the former `mcp.rasterizeOps`. `mcp.RenderRGBA`, `mcp.RenderPNG` and `game_screenshot` call `Rasterize`; release builds still compile `mcp`'s rasterizer out, and `TestReleaseBinaryLinksNoMCPToolSymbols` now forbids `softraster.Rasterize` instead of `mcp.rasterizeOps`.
- `RenderOps(w, h, d, Options)` is the former `gametest.renderOps` with `golden_shapes.go`. `gametest.RenderOps` calls it and keeps the color-vision filter, which depends on `a11y` and `postfx`.
- `sceneformat.RenderBuilt(built, w, h)` is the former `storecapture.renderBuiltScenePNG` without the PNG encoding, over `softraster.RenderRGBA`; storecapture encodes its result. It lives in `sceneformat` so that `softraster` never imports scene code.
- `(*sceneformat.SceneDoc).Has3D()` replaces `sceneDocHas3D` as the single implementation.

`mcp` keeps its own copies of the small affine, blend and Bresenham helpers its debug overlays draw with; they are not part of the rasterizer.

`pkg/softraster/deps_test.go` runs `go list -deps` and fails if the package reaches `testing` or the MCP server, on native and js/wasm.

## Alternatives considered

1. **Merge the two rasterizers into one**: one implementation is what the issue asked for, and it would end the drift between them. Rejected for now because no merge keeps both outputs byte-identical: every golden of one side would change, and choosing which side's pixels win is a rendering decision of its own, not part of making the code reachable.
2. **Make `gametest` depend on `mcp`'s rasterizer, or the reverse**: fewer packages. Rejected because each direction keeps the dependency the issue is about (`testing` or the MCP server) or changes one side's pixels.
3. **Put `RenderBuilt` in `softraster`**: one import for callers. Rejected because `softraster` would then depend on `sceneformat` and, through it, on `pkg/random`, which imports `testing` for `random.AssertDeterministic`, failing the dependency test.

## Consequences

- **Benefits**: a program can render 2D drawings, and with `sceneformat` 2D scene files, without the MCP server; `mcp`, `gametest` and storecapture produce byte-identical output (their goldens are unchanged, and a probe hashing `mcp.RenderRGBA`, `mcp.RenderPNG`, `gametest.RenderOps` and storecapture's PNGs over drawings with rectangles, line and curve paths, arcs, ellipses, round rectangles, dashes, shadows, `CompositeLighter`, `Clear`, `Clip`, images, vertices and text matched before and after the move).
- **Costs**: two rasterizers with different feature sets still exist, now side by side, and a caller has to choose; `docs/en/softraster.md` tabulates the difference. `sceneformat` itself still links `testing` through `pkg/random`, so a program that imports `sceneformat` is not yet free of it; moving `random.AssertDeterministic` and `AssertDeterministicSteps` to a test helper package would finish that.
