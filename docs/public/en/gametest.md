---
title: gametest
description: Drive a game in a test and compare its frames with golden images.
group: Tools & Workflow
order: 118
---

`game/gametest` rasterizes recorded `core.DrawOp` slices without a window or GPU, compares rendered frames against golden PNG fixtures, generates visual diff images, and extracts drawn image rectangles for structural assertions. [Testing games](testing.md) shows where these checks fit beside world, replay and playtest tests.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/gametest"
```

## Software rendering and golden checks

`RenderOps(width, height, ops, opts...)` replays recorded `core.DrawOp` operations—transforms, alpha, fills, strokes, rounded rects, arcs, ellipses, dashed lines, polygon paths, bitmap text, clears, images and `DrawAtlas`—into a deterministic premultiplied `*image.RGBA`. Source-over and additive `CompositeLighter` blending are supported. Other composite modes use source-over until the software rasterizer implements them. Bitmap `FillText` and `StrokeText` use the recorded alignment and baseline offsets. The rasterizer itself is [`softraster.RenderOps`](softraster.md), which a program outside tests can call without linking the `testing` package; `RenderOps` adds the color-vision filter on top.

Images drawn under `Drawing.SetShader` with a `sprite` color matrix or effect (`Batch.ColorMatrix`, `Sprite.ColorMatrix`, `Sprite.Effect`) come out as the CPU fallback under `-tags nsgo_noshader` draws them, so a golden asserts the same picture with or without the tag. Other shaded ops have no CPU version: their images draw unshaded and `DrawShader` draws nothing, as on a platform without canvas shading, and [`softraster.RenderOpsReport`](softraster.md#shaded-operations) counts them.

`AssertGolden(t, name, got)` compares `got` against `testdata/golden/<name>.png` (and `AssertOpsGolden` combines `RenderOps` with `AssertGolden`, and fails when the drawing has a shaded op `RenderOps` cannot draw). `AssertGoldenAt(t, goldenPath, got)` compares against any path, and `CompareGolden(got, goldenPath, update)` returns the diff image and mismatch count directly.

For rendered 3D frames that differ by a few rounding levels across architectures, `AssertGoldenTolerant(t, goldenPath, got, GoldenTolerance{Channel: 3, MaxRatio: 0.005})` accepts per-channel differences up to `Channel` and permits the larger of `MaxPixels` or `MaxRatio` of the image beyond that threshold. A frame whose size differs from the golden's always fails. `DiffImageTolerant` applies the same channel rule and marks only pixels beyond the tolerance in its diff image.

Before pixel-by-pixel comparison, `CompareGolden` round-trips `got` through PNG encoding and decoding so comparison runs in the non-premultiplied color space stored on disk. Premultiplied `*image.RGBA` frames with transparent backgrounds or partial alpha therefore match a freshly written golden with zero mismatches.

### Updating goldens

Pass `-update-golden` or set `UPDATE_GOLDEN=1` (`true` / `yes`) to write or overwrite golden PNGs instead of failing on differences:

```sh
go tool nsgo test ./pkg/gametest -update-golden
UPDATE_GOLDEN=1 go tool nsgo test ./pkg/gametest
```

## Where failure images go

When `AssertGolden` or `AssertGoldenAt` detects mismatched pixels, it writes two PNGs that outlive the test for inspection—the actual frame (`<name>.got.png`) and the visual diff (`<name>.diff.png`, unchanged pixels dimmed in grayscale and differing pixels highlighted in solid magenta `#ff00ff`)—and prints both paths in the failure message:

- **Default**: next to the golden file, at `<dir>/<name>.got.png` and `<dir>/<name>.diff.png` (for `AssertGolden(t, "scene", img)`, `testdata/golden/scene.got.png` and `testdata/golden/scene.diff.png`). Both patterns (`*.got.png` and `*.diff.png`) are ignored by Git.
- **Custom or CI directory**: set `GOLDEN_DIFF_DIR` to write failure images under that directory instead, so CI can upload one artifact folder. When the golden path lies under `testdata/golden/`, its relative subdirectory is preserved beneath `GOLDEN_DIFF_DIR` to avoid name collisions.

On a later passing or `-update-golden` run, `AssertGoldenAt` removes any stale `<name>.got.png` and `<name>.diff.png` at those paths.

## Comparing image draws

When a test checks where sprites land rather than exact pixels, `ImageDraws(ops)` replays transforms, alpha, composite modes and clips to return each drawn image rectangle regardless of whether it was recorded as individual `DrawImageFrom` ops or packed into a `DrawAtlas`. `AssertSameImages(t, got, want)` asserts that two op recordings produce the same sequence of image draws within floating-point tolerance (`1e-3`), with alphas within half a step of 255, since a `DrawAtlas` sprite carries its alpha in an 8-bit `Color`.

## Photosensitivity analysis

`NewPhotosensitivity(opts)` and `AnalyzePhotosensitivity(frames, opts)` run the shared analyzer in [`a11y/flash`](a11y.md#flash-analysis) over rendered frames and report every failing window, with its frames, flash count (`Flashes`) and covered share (`Area`):

- **General flash (`flash`)**: a pair of opposing changes of at least `0.1` in relative luminance (sRGB decoded to linear light) where the darker state is below `0.8`; a fade counts as one change. More than three flashes in any one second across more than the area limit fail (a 3 Hz strobe passes and a 5 Hz one fails).
- **Saturated-red flash (`red_flash`)**: WCAG 2.2's red flash, a transition to or from a saturated red (`R/(R+G+B) >= 0.8`) that moves more than `0.2` in CIE 1976 u'v' chromaticity, so a red strobe at constant luminance fails. `Red: flash.RedWCAG20` selects WCAG 2.0's red-excess test instead.
- **Stripe pattern (`pattern`)**: more than five regular light-dark stripe pairs at a flash's contrast over more than the area limit (ITU-R BT.1702, XAG 118); stripes drifting smoothly in one direction are exempt.

`PhotosensitivityOptions` is `flash.Options`: the area limit defaults to 25% of the whole frame (`Viewing: flash.ViewingTV`, ITU-R BT.1702); `flash.ViewingDesktop` measures it against the fullest 10-degree field instead (WCAG 2.2, a third of the frame each way), `Area` changes the share and `Grid` the analysis resolution. A frame whose size differs from the first, or an invalid option, is reported as an `error` failure.

Set `PhotosensitivityOptions.FrameRate` when frames were captured at a rate other than the default 60 Hz, such as `PhotosensitivityOptions{FrameRate: 30}`. For long replay loops or golden-frame tests, stream frames without retaining them in memory using `ps := gametest.NewPhotosensitivity(opts)` with `ps.Add(frame)`, `ps.AddDrawing(w, h, &d)`, or `ps.AssertGoldenAt(t, goldenPath, got)`, then call `ps.Assert(t)` (or `AssertPhotosensitivity(t, frames, opts)` for a slice). From the CLI, `go tool game check flashes <recording>` analyzes PNG frame directories, single PNGs, or `.replay.yaml` recordings (either directly against `-scene` or through project tests reading `gametest.EnvFlashRecording`).
