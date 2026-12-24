# Agent Note: postfx GPU parity fixtures keep pixel centers off frame texel edges

Status: implemented

## Problem

`TestMultiPassChainProgramNilAndEffectImagesAndResizeSlotReuse` (pkg/postfx) failed only on Linux under `xvfb-run`, with NSGo b271391 and d702e1b alike: the resized two-pass ColorLUT chain differed from `Pipeline.Reference` by 20 at (0,1), got the frame's row 0 (`{0 0 40}`), want its row 1 (`{0 20 46}`). The check drew the 16x12 frame over a 24x18 view. At that 2:3 ratio the center of every third output row and column maps exactly onto a frame texel edge (`1.5 / 18 * 12 = 1.0`), and the first effect's `Input(pos / rectSize() * image0Size())` floors that coordinate to pick a texel. Reference computes it in float64 and gets exactly 1.0, row 1; Metal gets row 1 too; Linux's OpenGL canvas shading gets row 0. Probes on the same host showed the last bit is not even stable between shaders there: `pos / rectSize() * vec2(16, 12)` came out exactly 1.0, the same expression with `image0Size()` one ULP above it, and `image0At` of it read row 0. GLSL allows division 2.5 ULP of error and lets compilers reorder float math, so which neighbour a nearest read takes at an exact edge is unspecified on every backend; the test asserted a tie-break the code never promised.

It is not the OpenGL render-target row order of nsgo-dev/nsgo#5488: a flipped intermediate would differ by up to 220 across the whole image, the Linux canvas path reads each stage back with `glReadPixels` before the next samples it, and only tie rows and columns differ.

## Decision

The resize check draws a frame the size of the view (`makeRichScene(24, 18)` for the 24x18 draw), as a game's frame grows with its view. Every pixel center then sits half a texel from the nearest edge, so float32 rounding on any backend cannot change the texel, and the check still proves slot reuse (`ResizeCount`) and GPU parity after the resize. The tolerance stays 2.

GPU-versus-Reference fixtures in pkg/postfx use frame-to-view ratios that keep pixel centers off texel edges: 1:1, or an integer upscale or odd integer downscale on each axis. A 2:3 ratio or an even downscale (2:1 puts every center on an edge) does not. The package's own half-resolution effects already avoid the same edges by tapping at ±0.5 texels (`kawaseDownSource` in blur.go, the bloom extract pre-filter in bloom_multipass.go).

## Alternatives considered

### Widen the tolerance to cover one gradient step

It would pass, but a tolerance of 20 on this fixture would also hide a real off-by-one-texel defect anywhere in the chain, which is exactly what parity checks exist to catch.

### Make the shader or Reference break ties the same way everywhere

Nudging the coordinate (for example by half an ULP) cannot match every compiler's rounding, and nearest upscaling at 2:3 looks the same whichever neighbour a tie takes, so no user sees the difference. Changing `Input`'s mapping for a test-only tie would alter every effect's sampling on every platform.

## Consequences

- The test passes on Linux OpenGL and still compares the resized multi-pass output with Reference pixel for pixel within 2.
- The 16x12-over-24x18 upscale is no longer under GPU parity; a later fixture that needs a non-integer ratio has to compare away from tie rows and columns or accept either neighbour there.
- [The d702e1b upgrade note](../process/2026-12-24-nsgo-main-d702e1b-upgrade.md) records this failure as predating that change; this note gives its cause.
