# Agent Note: ChromaKey unmixes a band of edge pixels and clears removed colour

Status: implemented

## Problem

`spriteframes.ChromaKey` ([sprite frame processing](../feature/2026-11-28-sprite-frame-processing.md)) left a key-coloured fringe on anti-aliased subjects (issue #4153). Despill only reached partly transparent pixels and opaque pixels next to a removed one, but a renderer's anti-aliased edge is two or more pixels deep, so the opaque pixels one step further in kept their spill. It clamped the key's dominant channel to the larger of the other two, which hides green but turns a red edge olive and a purple one teal. Removed pixels only got `A = 0` and kept the screen colour in RGB, so bilinear filtering or mip generation of the atlas bled green back into the edge.

## Decision

- **Removed pixels are transparent black.** Any pixel whose alpha ends at 0, from the key, the ramp or the source, comes out as `color.NRGBA{}` whatever `Despill` is, so filtering cannot pick up the key.
- **The edge is a band.** `KeyOptions.EdgeWidth` (2 when 0, negative refused) is how many 4-neighbour steps into the opaque subject, from a removed or partly transparent pixel, despill reaches. Partly transparent pixels are always in the band. Opaque pixels deeper than the band are interior.
- **Edge pixels are unmixed against the nearest interior colour.** A breadth-first search from the interior through band pixels gives each edge pixel the colour `q` of the nearest interior pixel at most `2*EdgeWidth+1` steps away, which covers a partly transparent ring up to `EdgeWidth+1` pixels thick. The pixel `p` is read as `a*q + (1-a)*key` by projecting it on that line. It is unmixed, taking `q` and the alpha `min(A, a*sourceA)`, only when its key channel is above `q`'s and it lies within `Tolerance + 8` of the line. `Tolerance` is how far the screen may stray from `Color`, which bounds how far a real blend with a gradient screen misses the line; the 8 absorbs 8-bit rounding.
- **Without a usable reference, the dominant channel goes to the mean.** An edge pixel with no interior pixel in reach (thin hair, a one-pixel line) or that fails the checks has the key's channel pulled to the mean of the other two, and only when that channel is its largest. The mean keeps hue where the old `max` made two channels equal.
- `Despill` scales both corrections linearly; 0 leaves every pixel's colour as keyed. Edge pixels change and interior references never do, so the result does not depend on visiting order and stays deterministic.

## Guards for hard-edged art

The key-channel check is what keeps pixel art unchanged. A darker shade of the interior colour lies close to the line toward green (green has low red and blue), so the residual check alone would unmix it into a lighter, partly transparent pixel. A blend with the key must raise the key's channel above the interior's, and a darker shade or a black outline does not. `TestChromaKeyKeepsHardEdgedPixelArt` keys a sprite with an outline, a darker shade, a yellow highlight and an enclosed hole at edge widths 0, 1 and 3, and compares every pixel with the source.

## Testing

- `TestChromaKeyRemovesAntiAliasedFringe` draws a red disc and a slanted purple bar at 4x4 supersampling on a green screen that brightens from left to right. After keying, no visible pixel has green as its largest channel, red and purple edges keep their dominant channel strictly, some pixels stay partly transparent, and every transparent pixel is transparent black. On the previous code it fails with 53 teal edge pixels, one green one and 1074 transparent pixels that keep the screen colour.
- `TestChromaKeyThinLineKeepsHue` checks the mean fallback on a one-pixel line with no interior.
- The existing ChromaKey tests pass unchanged; `TestChromaKeyClearsBackgroundAndEnclosedHoles` now goes through the fallback because, at the default width, its 6x6 subject has no interior pixel.

## Alternatives considered

- **Restoring the foreground as `(p - (1-a)*key) / a`** keeps shading that the nearest interior pixel lacks, but divides by a small `a` on the outermost pixels, amplifies screen gradient and noise there, and can produce out-of-range or green-dominant colours. The interior colour is stable, and at two pixels deep the shading lost is small.
- **Bleeding the nearest opaque colour into transparent pixels**, as texture packers do, gives better straight-alpha bilinear filtering than black. It belongs to packing: `atlaspack` already extrudes frame borders, and transparent black is the canonical form that `Anchor`'s padding and `image.NewNRGBA` already produce.
- **Unmixing every band pixel that lies near the line**, without the key-channel check: it catches the most spill but alters darker shades and outlines of hard-edged art.
- **Multiplying the ramp alpha by the unmix share** double-counts coverage, since both estimate the same thing; `min` never makes a pixel more opaque than either estimate says.

## Consequences

- `game sprite frames -despill` gets the band and the unmixing through the package defaults; the command gains no flag, and callers that need another depth set `EdgeWidth`.
- Keyed frames differ from earlier output on edge pixels and in the RGB of fully transparent pixels, so committed atlases built with `-key` change when they are regenerated.
- Despill costs two linear breadth-first passes per frame and per-pixel depth, reference and queue slices.
- A subject whose own colour lies between its interior and the key (a green rim light on a red body, say) is read as spill and unmixed to the interior colour.
