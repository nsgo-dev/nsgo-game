---
title: softraster
description: Draw the game on the CPU for tests and tools.
group: Tools & Workflow
order: 123
---

`game/softraster` plays a recorded `core.Drawing` into an `*image.RGBA` on the CPU, without a window or GPU, and gives the same pixels on every platform. It depends only on the standard library and `nsgo/core`, so a production command line that renders 2D frames links neither the `testing` package (as [`gametest`](gametest.md) does) nor the MCP server (as [`mcp`](mcp.md) does). Both of those packages call it.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/softraster"
```

## Two rasterizers

The package holds the two software rasterizers NSGo Game uses. They support different operations, so the same drawing can come out differently, and each keeps the exact output its callers' golden images were recorded with.

| | `Rasterize` / `RenderRGBA` | `RenderOps` |
| --- | --- | --- |
| Used by | `mcp.RenderRGBA`, `mcp.RenderPNG`, `game_screenshot`, store captures, `sceneformat.RenderBuilt` | `gametest.RenderOps` and its goldens |
| Draws | rectangles, paths of lines, arcs and Bezier curves, `Clear`, `Clip`, images and atlas sprites | rectangles, round rectangles, arcs, ellipses, line and Bezier paths, bitmap text, linear, radial and conic gradients, `Clear`, `Clip` (`NonZero` and `EvenOdd`), images, atlas sprites, vertices and offscreen drawings |
| Effects | global alpha; source-over only | global alpha, line dashes, shadows, and all 26 W3C `core.CompositeOp` Porter-Duff and Photoshop blend modes |
| Leaves out | round rectangles, ellipses, text, gradients, vertices, other composite modes, dashes and shadows, counted in `Skipped.Ops`; URI, `asset:` and offscreen images, counted in `Skipped.Images`; shader programs, uncounted | shader programs without a CPU version, counted by `RenderOpsReport` |
| Background | a `core.Color`; zero or transparent leaves the image transparent | `Options.Background`, a `color.RGBA` |
| Images | in-memory sources (`Pixels` or `Data`) and the drawing's own buffers | the same, plus `Options.Images` for URI sources |

`RenderRGBA(d, width, height, background)` refuses a size that is not positive, wider or taller than `MaxSide` (8192) or larger than `MaxPixels` (4096 × 4096); `Rasterize` and `RenderOps` return an empty image for a size that is not positive and check nothing else.

```go
var d core.Drawing
d.SetFillColor(core.RGB(0xf0b428)).FillRect(8, 8, 48, 32)
img, err := softraster.RenderRGBA(&d, 64, 48, core.RGB(0x10141f))
```

## Shaded operations

A shader program is GPU code, so `RenderOps` draws an op shaded by one (`Drawing.SetShader`, `DrawShader`) only when the program has a CPU version. The color matrix and effect paints [`sprite`](sprite.md) shades sprites with have one in any program that links `softraster`, and draw as `sprite`'s CPU fallback under `-tags nsgo_noshader` does, shading the source image texel by texel before sampling it. Other programs, including a custom `Batch.Shader` and the filters' `DrawShader` passes, draw as on a platform without canvas shading: images unshaded, `DrawShader` not at all. `RenderOpsReport` draws the same image and counts those ops by kind in `Report.Unshaded`, and `gametest.AssertOpsGolden` fails on them. `Rasterize` draws every shaded image unshaded and skips `DrawShader` without counting either.

## Rendering a 2D scene file

`sceneformat.RenderBuilt(built, width, height)` draws a built 2D scene through `RenderRGBA`, scaled uniformly to fit and centered over its background color, the way store captures render their shots, and `SceneDoc.Has3D()` tells a scene that needs the 3D renderer from one that does not ([Rendering a scene file headless](scene.md#rendering-a-scene-file-headless)).
