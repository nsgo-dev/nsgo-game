# Agent Note: postfx Kawase downsample and GPU parity fixtures keep taps off texel edges

Status: implemented

## Problem

A full `go tool nsgo test ./...` on blackmac (darwin/amd64, AMD GPU through Metal) failed three GPU-versus-Reference checks in pkg/postfx that pass on Apple GPUs:

- `TestMultiPassResolutionScaleAndLifecycleGuards`: half-scale-then-full max channel diff 39 at (8,8).
- `TestBlurGaussianAndKawase`: Kawase blur diff 3 at (11,4).
- `TestOverSpriteBatchCanvasMatchesReferenceAndPreservesTouches/builtin-bloom`: diff 9 at (14,16).

Each reads its input with a nearest read at a point exactly on a texel edge, where which neighbour it takes depends on the last bit of float32 arithmetic ([the resize parity note](../testing/2026-12-24-postfx-gpu-parity-off-texel-edges.md) traced the same tie on Linux OpenGL). Reference computes the point in float64 and floors it; Apple's GPUs happen to agree, AMD's do not.

- The half-scale Gaussian ran a 2:1 downscale of a 32x24 frame. Every stage pixel center maps to `pos = 2*px + 1`, the corner of four frame texels, and the blur's taps step by whole pixels from there, so every tap is a tie.
- `NewBlurPipeline(BlurConfig{Mode: BlurKawase, Radius: 3, Passes: 2})` gives `Offset` 1.5. `kawaseDownSource` put its outer taps at `pos ± (Offset+0.5)` = `2*px + 1 ± 2`, again on texel edges, although its comment promised pixel centers. This one is a defect in the effect, not only in the fixture: Reference took the pixel past the edge on both sides, so the kernel reached 2.5 pixels right and down but 1.5 left and up, and its "symmetric" claim held only for whole-number offsets. `NewBlurPipeline` produces a whole `Offset+0.5` whenever `Radius/Passes` is a half-integer (and at its 0.5 floor), and `NewBloomPipeline` passes its fractional `Radius` straight to the same effect.
- The single-pass `Bloom` fixture used `Radius` 3: its inner ring's axis taps sit 1.5 pixels from a pixel center, on an edge.

## Decision

`kawaseDownSource` and `kawaseDownReference` place the outer taps at `±(floor(Offset+0.5)+0.5)`, the pixel centers nearest `±(Offset+0.5)`. In a 2x downsample that reads exactly the pixels the old taps read whenever `Offset+0.5` is not whole (a nearest read at `2*px+1+b` already took the pixel centered `floor(b)+0.5` away on each side), and at a whole `Offset+0.5` it takes the outer pixel on both sides, so the kernel is symmetric and lands on centers on every GPU. `TestKawaseBlurKeepsMirrorSymmetryAtWholeOffsetEdges` blurs a mirror-symmetric frame at offsets 1.5 and 0.5 on the CPU and fails on the old taps.

The Gaussian and Bloom fixtures follow the rule from the resize note instead: `TestMultiPassResolutionScaleAndLifecycleGuards` draws a 33x25 frame, whose 17x13 half-scale stage keeps every center at least 1/34 of a texel from an edge, and the `builtin-bloom` case uses `Radius` 2.5, whose taps all sit at least 0.04 of a pixel from an edge. Tolerances stay 2 and 3.

## Alternatives considered

### Widen the tolerances

A tolerance of 39 would hide a real off-by-one-texel defect anywhere in these chains, which is what the parity checks exist to catch.

### Round the Kawase offset in NewBlurPipeline

Choosing a whole `Offset` there would fix the blur pipeline but not `NewBloomPipeline` or a caller setting `Offset` itself, and it would change the reach of every non-tie radius, which the tap rounding leaves as it was.

### Snap the Gaussian's or Bloom's taps the same way

The Gaussian's ties come from the stage mapping (`pos / rectSize() * image0Size()`), shared by every effect: moving it changes every effect's sampling, as the resize note found. Bloom's ring radius is a continuous user setting; a ring tap on an edge is a tie in either direction, and no user sees which neighbour it takes.

## Consequences

- The three checks pass on AMD Metal (blackmac) and the whole package passes there and on Linux OpenGL under `xvfb-run` (pbuild); the new symmetry test fails on the old taps on blackmac.
- A Kawase downsample with a whole `Offset+0.5` reads one pixel farther on the left and top than before; every other offset reads the same pixels in a 2x step. A downsample whose input is not exactly twice its size (an odd dimension rounding up) can now read a neighbouring pixel at some outer taps.
- `kawaseUpSource` and `bloomUpsampleSource` tap at `pos ± Offset` from quarter-pixel positions in a 2x upsample, so an `Offset` ending in .25 or .75 still puts taps on edges; no built-in pipeline produces one at its defaults.
