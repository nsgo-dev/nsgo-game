# Agent Note: Paint gradients in softraster.RenderOps

Status: implemented

## Problem

`softraster.RenderOps` ignored `DrawFillGradient` and `DrawStrokeGradient` and kept the color a recording sets before them, the gradient's first stop (#5245). `lights2d` draws every light as a radial gradient from its color to transparent, so a point light came out as an opaque disc, and a gradient that starts transparent drew nothing. No report counted it.

## Decision

`pkg/softraster/paint.go` holds `paint`, what a fill, stroke or text is drawn with: a premultiplied color, or a gradient with the matrix from pixels to gradient space. The shape functions take a `paint` instead of four channels and call its `blend`, which samples the gradient at the pixel's center.

- The gradient lies in the coordinates its shape is painted in, so the matrix is the inverse of the canvas's transform at the `Fill` or `Stroke` times the gradient's own. `shifted` moves it for the composite modes that draw into a second image first.
- Colors come from `CanvasGradient.At`, which NSGo has for players that sample gradients themselves: straight 8-bit sRGB between stops, and `Spread`. Offsets of radial gradients follow the web's two circles, and a gradient without a direction paints nothing, as there.
- Products are rounded before they are added, so arm64 does not fuse them and goldens hold on every platform.

Shadows stay one color. `Rasterize` still leaves gradients out and counts them in `Skipped.Ops`, because its callers' goldens and `skipped_ops` rest on that ([why there are two](../architecture/2026-12-09-softraster-package.md)).

## Alternatives considered

- **Render the shape's coverage into a mask, then color the mask**: no change to the shape functions. It needs an image of the shape's size per operation, and a spotlight records 16 fills.
- **Report gradients as unsupported, as shaded ops are**: `gametest.AssertOpsGolden` would then fail on every scene with a light, and a caller that wants the picture still could not get it.
- **Precompute a table of colors per gradient**: faster for large fills, but a table quantizes the offset, so a hard stop would move by up to half an entry.

## Consequences

- Goldens of drawings with gradients change once. Drawings without them keep their bytes.
- `pkg/softraster/gradient_test.go` checks each kind, spread, transform, state and composite path against the analytic color, and `pkg/lights2d/raster_test.go` checks lights against `Scene.EvaluateAt`.
