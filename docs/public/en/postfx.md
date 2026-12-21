---
title: postfx
description: Chain bloom, vignette, CRT and other shader effects over the game view.
group: 2D Games
order: 46
---

`game/postfx` draws a game's canvas or pixel buffer through a fused chain of shader passes, in order, with uniforms animated on the platform's frame clock.

Use `postfx.Over` to run a chain over a `core.Canvas` subtree (sprites, tilemaps, scenes, lights, particles and text) while leaving HUD views outside and keeping child layout and touch/pointer input intact. Use `postfx.OverScreen` for the whole surface, and `postfx.View` when the game draws into a CPU pixel buffer (`core.ImageSource.Pixels`).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/postfx"
```

## Run a chain over the game canvas (`Over` and `OverScreen`)

`postfx.Over` wraps its `Children` in a `core.ShaderEffect` so `Input(pos)` reads what the children drew. Keep HUD and menu overlays outside `Over` so hit flashes, screen shake, bloom or CRT warp only affect the world:

```go
var worldFX = postfx.MustCompile(postfx.ShakeEffect(), postfx.FlashEffect())

shake := postfx.NewShake(cx, postfx.ShakeConfig{Seed: 42})
flash := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0x38BDF8)})

return core.View{
	Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
	Children: []core.Node{
		postfx.Over{
			Chain:           worldFX,
			Uniforms:        []core.Uniforms{shake.Uniforms(), flash.Uniforms()},
			MaxSampleOffset: 8,
			Style:           full,
			Children:        []core.Node{worldCanvas},
		},
		hudOverlay,
	},
}
```

- **Whole surface (`OverScreen`)**: place `postfx.OverScreen{Chain: chain, Uniforms: uniforms}` anywhere in the tree to post-process the entire window surface through `core.ScreenEffect`, for transitions or global accessibility looks such as `ColorVisionEffect`.
- **Full Kage and auxiliary textures (`Textures` / `TexturesFunc`)**: `Over` and `OverScreen` run the chain's compiled Kage program directly (`Chain.Program()`), so every chain `View` runs works over a canvas subtree or the whole surface — built-in non-textured effects, textured built-ins (`PaletteSwap`, `PaletteRamp`), custom Kage effects (`Compile`), and multi-pass fused chains mixing all of them. `Effect.Texture` binds automatically to `image1`–`image3` (`image0` is the captured children or surface); set `Over.Textures`/`Over.TexturesFunc` or `OverScreen.Textures`/`OverScreen.TexturesFunc` to replace textures per view without recompiling, or call `Chain.EffectImages` when building a `core.ShaderEffect` or `core.ScreenEffect` yourself. Set `OnError` to observe shader errors or unsupported platforms (`errors.ErrUnsupported`). A `nil` or empty chain leaves `Program` nil so no offscreen picture is captured.
- **Sample reach (`MaxSampleOffset`)**: passes that read neighboring pixels (such as `ShakeEffect`, `Bloom`, or a custom blur) expand the captured picture margin by `MaxSampleOffset` points. `Chain.MaxSampleOffset(uniforms)` sums each effect's `Effect.MaxSampleOffset` together with static numeric `Amplitude` (`ShakeEffect`) and `Radius` (`Bloom`), and `Over`/`OverScreen` automatically use at least that reach. When an animated node drives `Amplitude` or `Radius` (as `NewShake` does), set `Over.MaxSampleOffset` or `Effect.MaxSampleOffset` to the peak offset.
- **Targets and phone cost**: macOS, iOS, Windows, Linux, Android and Web picture the subtree or surface and run the effect on the GPU. HarmonyOS and mini programs do not picture views for shader effects and show the children unchanged. Capturing a view allocates and renders an offscreen picture every frame the children redraw; on mobile GPUs keep `Over` scoped to the gameplay canvas (not the whole UI), keep chains short, and stop or bypass heavy effects on low quality presets.

[`examples/starburst`](../../../examples/starburst/README.md) wraps its `sprite.Batch` arena canvas in `postfx.Over` with `ShakeEffect` and `FlashEffect` while keeping the HUD and touch controls responsive.

| Before (`postfx.Over` off) | After (`postfx.Over` with `ShakeEffect` + `FlashEffect` on Nova) |
| --- | --- |
| ![Starburst arena canvas before postfx.Over](../../screenshots/postfx-over-starburst/before.png) | ![Starburst arena canvas through postfx.Over with screen shake and Nova flash](../../screenshots/postfx-over-starburst/after.png) |

## Write an effect

An effect is a fragment program in Kage, Go's syntax for shaders (`core.CompileShader`). It defines `Effect`, which returns the premultiplied color of a point of the frame, in the frame's pixels from its top left corner, and reads the pass before it with `Input(pos)` and the frame's size with `InputSize()`. The first effect's `Input` reads the frame itself: the pixel under the point, transparent outside the frame. Exported package-level variables are the effect's uniforms.

```go
const invert = `package main

// Amount is how far the colors turn, 0 to 1.
var Amount float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	turned := vec4(c.a-c.r, c.a-c.g, c.a-c.b, c.a)
	return c + (turned-c)*Amount
}
`

const smear = `package main

// Offset is how far to the right, in the frame's pixels, the second tap reads.
var Offset float

func Effect(pos vec2) vec4 {
	p := vec2(min(pos.x+Offset, InputSize().x-0.5), pos.y)
	return (Input(pos) + Input(p)) * 0.5
}
`
```

An effect does not declare `Input`, `InputSize`, `Texture`, `TextureSize` or `Fragment`, imports nothing, reads the frame only through `Input` (not `image0At`), reads an optional extra texture through `Texture(pos)` and `TextureSize()` (up to 3 textured effects per chain, bound to `image1` through `image3`), works in the frame's pixels (not the view's `rectSize` or `pixelScale`), and uses no name that starts with `__`, which the shader compiler keeps, or with `p` or `P`, digits and `_`, which the chain gives its declarations.

## Chain effects

`Compile` fuses effects into one program, the first drawn over the frame and each next over the one before it. Each effect's `Input` calls the effect before it, so the passes run in one draw with no texture between them. Each source is compiled on its own first, so an error names the effect and gives the line and column in its source.

```go
var post = postfx.MustCompile(
	postfx.Effect{Name: "invert", Source: invert},
	postfx.Effect{Name: "smear", Source: smear},
)
```

- Each effect keeps its own names: two effects may both declare `Amount`, a helper `func blend` or a `const half`, and their uniforms are set per effect.
- A pass that reads its input at several points runs the passes before it at each of them: a 2-tap pass over a 2-tap pass reads the frame 4 times. Put the passes that read many points first, or keep chains short.
- `Compile()` of no effects draws the frame as it is. `Chain.Source` returns the fused program, the same for the same effects.

## Draw the game view

`postfx.View` is a `core.Shader` whose image is the frame, stretched over its box. Give the box the frame's aspect ratio for square pixels, as `screen.Viewport` places a virtual canvas. `Uniforms` holds each effect's values in the chain's order; `FrameFunc` and `UniformsFunc` follow signals.

```go
frame := image.NewRGBA(image.Rect(0, 0, 320, 180))
version := core.NewSignal(cx, uint64(0))
// Each frame: draw into frame, then version.Set(version.GetUntracked() + 1).

return postfx.View{
	Chain:     post,
	FrameFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame, Version: version.Get()} },
	Uniforms:  []core.Uniforms{{"Amount": 0.6}, {"Offset": 1}},
	Style:     core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

A nil `Chain` draws the frame as it is. `Chain.Uniforms` maps per-effect uniforms onto the program's names when you build a `core.Shader` yourself, and panics on a name an effect does not declare.

## Animate on the frame clock

A uniform set to a `core.AnimatedNode` follows the platform's frame clock with no commit per frame. `Clock(cx, period)` returns a value counting seconds from 0 up to `period` and from 0 again; pick a period after which the effect looks as it started, as the value jumps back to 0.

```go
pulse := postfx.Clock(cx, 2*time.Second)
postfx.View{Chain: post, Frame: src, Uniforms: []core.Uniforms{{"Amount": pulse}, {"Offset": 1}}}
```

Any other node works too, such as a `core.Timing` a game starts when the player is hit. Values that change only now and then can come from `UniformsFunc`, at the cost of a commit each change.

## Bloom

`Bloom()` returns a ready effect that makes the frame's highlights glow in one pass, with no texture between passes: over each point it adds the bright part of its input at the point and at 16 points around it, on an inner ring at half the radius and an outer ring at the radius. Its uniforms are `Threshold`, the luminance from 0 to 1 above which a pixel glows, clamped to that range; `Intensity`, how much glow is added, where 0 or less, the default, passes its input through unchanged, 1 to 2 is a strong bloom and values above 1000 act as 1000; and `Radius`, how far in the frame's pixels the glow reaches.

```go
post := postfx.MustCompile(postfx.Bloom(), postfx.Effect{Name: "invert", Source: invert})
postfx.View{Chain: post, Frame: src, Uniforms: []core.Uniforms{{"Threshold": 0.6, "Intensity": 1.5, "Radius": 4}}}
```

- The glow adds light: colors stay premultiplied, and a translucent pixel near a highlight becomes more opaque.
- `Threshold` is compared with the luminance of the premultiplied color, so a translucent pixel glows in proportion to its alpha: white at half alpha has a luminance of 0.5 and stays below a threshold of 0.6.
- Each point reads its input 17 times, and a chain runs the effects before it at each of them, so put `Bloom` first or after effects that read their input once.
- It approximates a blurred bright pass: at a large radius the glow is a soft star rather than a smooth disc. Keep `Radius` to a few pixels of the frame, and animate `Intensity` for a pulse.
- `Bloom` carries its own `Reference`, so a chain with it draws a reference picture headless.

## CRT and scanlines

`CRT()` returns a ready effect that bends the frame onto a curved cathode-ray tube and draws horizontal scanlines along the curve in one pass. Its uniforms are `Curvature`, the barrel distortion strength, where 0 or less, the default, or NaN leaves the frame flat, 0.1 to 0.3 is a typical CRT curve and values above 4 act as 4; `Scanlines`, from 0 to 1, how dark the gaps between scanlines turn, where 0 leaves the brightness unchanged, 1 turns the troughs black and values outside 0 to 1 are clamped; and `Lines`, how many scanlines span the frame's height, where 0 or less, the default, draws one scanline per pixel row of the frame and values above 16384 act as 16384.

```go
post := postfx.MustCompile(postfx.Bloom(), postfx.CRT(), postfx.VignetteEffect())
postfx.View{
	Chain:    post,
	Frame:    src,
	Uniforms: []core.Uniforms{{"Threshold": 0.6, "Intensity": 1.2, "Radius": 3}, {"Curvature": 0.25, "Scanlines": 0.35}},
	Style:    core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

- Setting `Curvature` without `Scanlines` curves the frame alone; setting `Scanlines` without `Curvature` draws flat scanlines; leaving both 0 or less passes the input through unchanged.
- The four edge midpoints stay pinned to the frame border while the corners pull inward onto an opaque black bezel. Inside the screen, scanlines darken RGB while keeping each pixel's alpha, so colors stay premultiplied.
- With `Lines` left 0, one scanline per pixel row shows as alternating bright and dark rows when the view scales the frame up (at 2x or higher); set `Lines` to half the frame's height or less when drawing a frame at 1:1.
- Each point reads its input at most once, so `CRT` can follow multi-tap passes such as `Bloom` without multiplying their taps, and chains with `VignetteEffect` when darkened corners are also wanted.
- `CRT` carries its own `Reference`, so a chain with it draws a reference picture headless.

## Lens distortion, chromatic aberration and film grain

Three camera-look finishing effects ship with CPU `Reference` functions, `Over` and `OverScreen` support, and animated uniforms (`core.AnimatedNode`):

| Effect | Uniforms | What it draws |
| --- | --- | --- |
| `LensDistortionEffect()` | `K1`, `K2`, `Scale` | Radial Brown-Conrady distortion around the frame center, `r' = r*(1 + K1*r^2 + K2*r^4) / Scale`, with `r` normalized to the half-diagonal. Positive `K1`/`K2` produce barrel distortion and negative values produce pincushion (NaN acts as 0; clamped to `-16..16`). `Scale` (default 1 when 0, negative or NaN; clamped to `1/16..16`) zooms the sampled image: above 1 zooms in (set it to `1 + K1 + K2` to hide transparent barrel corners) and below 1 zooms out. Out-of-frame samples read transparent, as `Input` does. One `Input` tap per pixel. |
| `ChromaticAberrationEffect()` | `Amount`, `Center` | Radial per-channel color fringe: samples red at `center + d*(1 + Amount*r^2)`, green unshifted at `pos`, and blue at `center + d*(1 - Amount*r^2)`, where `Amount` is a fraction of the half-diagonal at the corners and `Center` is a normalized `vec2` in `[0, 1]` defaulting to `(0.5, 0.5)` when `(0, 0)` or non-finite. Keeps each pixel's alpha and clamps RGB to `[0, alpha]` so colors stay premultiplied. Three `Input` taps per pixel. |
| `FilmGrainEffect()` | `Strength`, `Size`, `Seed`, `Frame` | Deterministic zero-mean luminance noise added to unpremultiplied RGB and re-premultiplied while keeping alpha. `Strength` is clamped to `[0, 1]` (0 or NaN passes through unchanged), `Size` is the grain cell size in frame pixels (default 1), and `Seed` and `Frame` select the pattern. Built from exact float32 integer arithmetic below `2^24` with `floor` and power-of-2 `mod` (never `fract(sin(x))`), so GPU shaders and CPU `Reference` agree identically. One `Input` tap per pixel. |

```go
post := postfx.MustCompile(
	postfx.LensDistortionEffect(),
	postfx.ChromaticAberrationEffect(),
	postfx.VignetteEffect(),
	postfx.FilmGrainEffect(),
)
postfx.View{
	Chain: post,
	Frame: src,
	Uniforms: []core.Uniforms{
		{"K1": 0.08, "K2": 0.02, "Scale": 1.1},
		{"Amount": 0.004},
		{"Strength": 0.5, "Radius": 0.55, "Softness": 0.4},
		{"Strength": 0.06, "Size": 1.5, "Seed": 7, "Frame": frameIndex},
	},
	Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

- **Tap count in fused chains**: like `Bloom`, `ChromaticAberrationEffect` reads its input 3 times per pixel and multiplies the taps of every pass before it in a fused chain, so put it first or after single-tap passes (such as `LensDistortionEffect`), not after multi-tap passes such as `Bloom`. Both `LensDistortionEffect` and `FilmGrainEffect` read their input once per pixel.
- Scene files can configure all four camera-look passes (`distortion`, `chromaticAberration`, `vignette`, `grain`) under `environment.lens` and build the chain with `scenemodel.Environment.LensChain(frame)` ([scene3d](scene3d.md#scene-environment-lens-effects)).
## Vignette, flash and shake

The package ships three effects with their `Reference` functions, so a chain of them draws reference pictures. Each returns a fresh `Effect` to put in a chain.

| Effect | Uniforms | What it draws |
| --- | --- | --- |
| `VignetteEffect()` | `Strength`, `Radius`, `Softness`, `Color` | Turns the edges toward `Color` (black when left out), keeping each pixel's alpha. The distance runs from 0 at the center to 1 at the corners, round in the frame's pixels; the edges start to turn at `Radius` and turn all the way, eased, over `Softness`, as far as `Strength` (0 to 1). |
| `FlashEffect()` | `Amount`, `Color` | Turns the whole frame toward the opaque `Color` by `Amount`, 0 to 1. |
| `ShakeEffect()` | `Amplitude`, `Time`, `Frequency`, `Phase` | Moves the frame by up to `Amplitude` pixels along each direction, swaying `Frequency` times a second on `Time` (seconds), started by the four `Phase` angles, and reads the frame's edge where it moves off it. An offset that is not finite, or 1e30 pixels or more, leaves the frame in place. `ShakeOffset` gives the same offset in Go for uniforms set to plain numbers. |

A uniform left out is 0, so each draws the frame as it is until it is set. Put the shake first, so the passes after it draw over the moved frame, and the flash last:

```go
post := postfx.MustCompile(postfx.ShakeEffect(), postfx.VignetteEffect(), postfx.FlashEffect())
```

`NewFlash` and `NewShake` animate the flash's and the shake's uniforms on the frame clock, with no commit per frame. `Trigger` starts one, in place of one still running, and `Stop` ends it at once:

- `Flash.Trigger(peak, fade)` sets `Amount` to `peak` and fades it to 0 over `fade`, easing out.
- `Shake.Trigger(amplitude, d)` sets `Amplitude` and decays it to 0 over `d`, easing out, while `Time` runs from 0. Each trigger takes its next four phases from `ShakeConfig.Seed`, so a replay with the same seed shakes the same way. `ShakeConfig.Frequency` is 12 when left 0.

```go
assist := a11y.NewAssist(cx, "")
flash := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xffffff), ReduceMotion: assist.ReduceMotion})
shake := postfx.NewShake(cx, postfx.ShakeConfig{Seed: 42, ReduceMotion: assist.ReduceMotion})
vignette := core.Uniforms{"Strength": 0.8, "Radius": 0.4, "Softness": 0.6}

onHit := func() {
	flash.Trigger(0.7, 300*time.Millisecond)
	shake.Trigger(6, 400*time.Millisecond)
}

return postfx.View{
	Chain:     post,
	FrameFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame, Version: version.Get()} },
	Uniforms:  []core.Uniforms{shake.Uniforms(), vignette, flash.Uniforms()},
	Style:     core.Style{Width: core.Pt(640), Height: core.Pt(360)},
}
```

Flashes and shakes follow reduced motion: `Trigger` does nothing and returns false while `ReduceMotion` reports true. Pass `a11y.Assist`'s `ReduceMotion`, which follows the player's choice and else the platform's; when `ReduceMotion` is nil, the platform's setting is asked. A peak, amplitude or duration of 0 or less does not start one either, and leaves a running one alone: `Stop` ends it, unlike `tilemap.Camera.Shake`, which a zero intensity cancels.

### Photosensitivity

More than three flashes in a second, or a flash of saturated red, can trigger a photosensitive seizure (WCAG 2.3.1, XAG 118), so `Flash` keeps to these limits:

- `Trigger` runs at most `MaxFlashesPerSecond` (3) times in any one second on the scope's clock, and returns false past that. Each `Flash` has a `FlashLimiter` of its own unless `FlashConfig.Limiter` sets one: share one between every full-screen flash of a screen so that together they stay within the limit. `FlashLimiter.MaxPerSecond` lowers the limit; 0, or more than 3, means 3.
- When `Trigger` runs while the previous flash (on the same `Flash` or its shared `FlashLimiter`) is still fading, the peak is reduced proportionally to the remaining fade (up to 50% reduction) so overlapping hits do not stack sharp luminance spikes; calling `Stop` clears the active fade.
- `NewFlash` desaturates a saturated-red `Color`, one whose red is 80% or more of its red, green and blue together, to the gray of the same relative luminance.
- While `FlashConfig.ReduceFlashes` reports true, a flash runs as a low-contrast tint: its peak is at most `ReducedFlashPeak` (0.2) and it fades over at least `ReducedFlashFade` (100 ms). Pass `a11y.Assist`'s `ReduceFlashes`, the player's Reduce Flashes setting, which is separate from reduced motion.

```go
flashes := &postfx.FlashLimiter{}
hit := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xffffff), ReduceMotion: assist.ReduceMotion, ReduceFlashes: assist.ReduceFlashes, Limiter: flashes})
lightning := postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0xd8e8ff), ReduceMotion: assist.ReduceMotion, ReduceFlashes: assist.ReduceFlashes, Limiter: flashes})
```

## Palette swap

Two ready effects map colors through a palette texture, bound to `Effect.Texture` and read through `Texture(pos)` and `TextureSize()`. Both carry their own `Reference`, so a chain with them draws reference pictures headless whenever the palette has `Pixels` or PNG `Data`.

- `PaletteSwap(palette)` swaps colors by key: row `0` holds up to 256 source colors (transparent cells are skipped), and each row from `0` to `height - 1` holds a target palette. Its uniforms are `Amount`, 0 to 1 (0 or less, the default, passes its input through unchanged); `Row`, from `0` to `height - 1`, where fractional values blend linearly between adjacent rows; and `Tolerance`, the largest per-channel difference in straight RGB that matches a key in row `0`. Values at or below `0.002/alpha` (including 0, the default) match exact 8-bit colors; larger values pick the nearest matching key in Euclidean RGB distance, and `1` snaps every non-transparent color to its nearest key. Unmatched colors and transparent pixels pass through unchanged.
- `PaletteRamp(palette)` maps each pixel's straight Rec. 709 luminance into a dark-to-light palette row of any width (`0` at column `0`, `1` at column `width - 1`), with `Amount` (0 to 1) and `Row` (0 to `height - 1`, fractional values blending adjacent rows).

`PaletteImage(rows...)` builds a premultiplied `*image.RGBA` palette texture from rows of `core.Color` values:

```go
pal := postfx.PaletteImage(
	[]core.Color{core.RGB(0xd03030), core.RGB(0xf0c030), core.RGB(0x3060d0)}, // row 0: keys
	[]core.Color{core.RGB(0x40c8f0), core.RGB(0xe0f8ff), core.RGB(0x205090)}, // row 1: ice theme
	[]core.Color{core.RGB(0x8838c8), core.RGB(0xb8f040), core.RGB(0x386030)}, // row 2: poison theme
)
post := postfx.MustCompile(postfx.PaletteSwap(core.ImageSource{Pixels: pal, Version: 1}))

return postfx.View{
	Chain:    post,
	Frame:    src,
	Uniforms: []core.Uniforms{{"Amount": 1, "Row": 1}},
}
```

- Colors stay premultiplied: a matched pixel's alpha multiplies the target palette entry's premultiplied color, so translucent sprites keep their alpha and a palette entry may be translucent or transparent.
- Animate `Amount` or `Row` with a `core.AnimatedNode` to fade or crossfade palettes on the frame clock with no texture re-upload.
- To replace a textured effect's image per view without recompiling the chain, set `Textures` or `TexturesFunc` on `View`, `Over` or `OverScreen` (or call `Chain.Images` when building a `core.Shader` yourself, `Chain.EffectImages` when building a `core.ShaderEffect`/`core.ScreenEffect`, and `Chain.ReferenceWithTextures` in headless tests).

## Color-vision filter

`ColorVisionEffect(mode, severity, correct)` returns a ready effect that either simulates a color-vision deficiency (`correct == false`, using the same linear-RGB Viénot/Brettel/Machado dichromacy matrices as `a11y.Simulate`) or applies daltonization correction (`correct == true`, shifting lost chromatic contrast into channels the viewer can perceive). Supported modes are `ColorVisionNone`, `ColorVisionProtanopia`, `ColorVisionDeuteranopia`, `ColorVisionTritanopia`, `ColorVisionHighContrast` (which boosts sRGB tonal contrast around mid-gray when correcting and passes through unchanged when simulating), and `ColorVisionAchromatopsia` (which keeps only Rec. 709 luminance when simulating and passes through unchanged when correcting).

```go
// Read the player's Color-Blind Mode and Strength from a11y.Assist:
var passes []postfx.Effect
passes = append(passes, postfx.Bloom())
if cvd, ok := assist.ColorVisionFilter(); ok {
	passes = append(passes, cvd)
}
post := postfx.MustCompile(passes...)
```

- `severity` is clamped to `[0, 1]` (NaN acts as `0`). When `mode` is `ColorVisionNone` or `severity <= 0`, the effect passes its input through unchanged.
- `ColorVisionMatrix(mode, severity, correct)` exposes the 3×3 linear-RGB matrix directly; neutral grays remain invariant across all deficiency modes, and premultiplied alpha is preserved.
- Each output pixel reads its input once, so `ColorVisionEffect` can sit at the end of a chain after multi-tap passes such as `Bloom` without multiplying taps, and carries a CPU `Reference` matching `a11y.Simulate` for headless verification.

## Reference pictures

Headless tests have no GPU, so `Chain.Reference(frame, width, height, uniforms)` draws the chain on the CPU with each effect's `Reference` function, at the per-effect uniforms a `View` would set, mapping each output pixel's center onto the frame as the GPU does. `Float` reads a number uniform, and a uniform left out is 0, as on the GPU. Compare the result with a golden PNG from `gametest`:

```go
invertRef := func(in postfx.Input, u core.Uniforms, x, y float64) [4]float64 {
	c, amount := in.At(x, y), postfx.Float(u, "Amount")
	for k := range 3 {
		c[k] += (c[3] - 2*c[k]) * amount
	}
	return c
}
chain := postfx.MustCompile(postfx.Effect{Source: invert, Reference: invertRef}, ...)
got, err := chain.Reference(frame, 640, 360, []core.Uniforms{{"Amount": 0.6}, {"Offset": 1}})
```

`Reference` returns an error when an effect has no `Reference`, for a uniform an effect does not declare, and for one set to an animated node such as `Clock`'s, whose value only the platform knows: pass the number to draw it at instead.

[`examples/features/effects-chain`](../../../examples/features/effects-chain/README.md) chains `VignetteEffect` and `FlashEffect` and draws their reference picture without assets.

## Multi-pass pipelines (`Pipeline`)

Setting `Effect.Barrier = true` (for effects after index 0) or `Effect.ResolutionScale` in `(0, 1]` partitions a chain into multiple offscreen render passes instead of fusing every pass into one shader. Chaining two N-tap passes across a barrier evaluates `2N` taps instead of `N^2` fused taps, and each stage receives its own 3-texture budget. Chains with no barriers and scale 1 retain the original zero-overhead single fused program.

Use `CompilePipeline` / `MustCompilePipeline` (or `NewPipeline(chain)`) to run multi-pass stages via reusable `core.OffscreenCanvas` targets and `Drawing.DrawShader`, with matching intermediate `*image.RGBA` buffers in `Pipeline.Reference`:

```go
blurH := postfx.BlurEffect()
blurV := postfx.BlurEffect()
blurV.Barrier = true

pipe := postfx.MustCompilePipeline(blurH, blurV)
defer pipe.Dispose()

uniforms := []core.Uniforms{
	{"Radius": float32(6), "Direction": []float32{1, 0}},
	{"Radius": float32(6), "Direction": []float32{0, 1}},
}
pipe.Draw(d, frameSrc, bounds, uniforms, nil)
```

- `Pipeline.Dispose()` is idempotent and releases cached offscreen target metadata; resizing `bounds` updates intermediate target dimensions in place while preserving target IDs.
- On builds without shader compilation (`nsgo_noshader`), `Compile` leaves `Program()` nil while `Reference` stays available and `Pipeline.Draw` falls back cleanly without recording shader operations.

## Separable Gaussian and Dual-Kawase blur

- `BlurEffect()` runs a 13-tap 1D separable Gaussian blur along `Direction` (`[1, 0]` default) with `Radius` in pixels (clamped to `[0, 64]`; `0` or non-finite is identity).
- `KawaseDownEffect()` and `KawaseUpEffect()` run symmetric downsample and 9-tap tent-filter upsample Dual-Kawase passes driven by `Offset` (clamped to `[0, 64]`).
- `BlurPasses(cfg)` and `NewBlurPipeline(cfg)` build barrier-separated multi-pass Gaussian (`BlurGaussian`) or Dual-Kawase pyramid (`BlurKawase`) pipelines from `BlurConfig{Mode, Radius, Passes, ResolutionScale}`.

## Multi-pass mip-chain bloom (`BloomPipeline`)

`NewBloomPipeline(cfg)` / `MustNewBloomPipeline(cfg)` run true multi-pass 2D mip-chain bloom: bright threshold extraction (`BloomExtractEffect`) -> downsampled Dual-Kawase blur pyramid (`KawaseDownEffect`) -> tent-filter upsample accumulation (`BloomUpsampleEffect`) -> bilinear additive composite over the original scene (`BloomCompositeEffect`).

```go
bloom := postfx.MustNewBloomPipeline(postfx.DefaultBloomConfig())
defer bloom.Dispose()

bloom.Draw(d, frameSrc, bounds)
```

- Configure `Threshold`, `SoftKnee`, `Intensity`, `Radius`, `Scatter`, and `MipLevels` (`1..6`, default `4`). Call `SetConfig` to update runtime parameters without recompiling shaders; `Intensity <= 0` or `NaN` leaves the frame unchanged.
- Existing single-pass `Bloom()` remains unchanged for zero-barrier fused chains.

## Color matrix and LUT color grading

- `ColorMatrixEffect()` applies a 4×5 straight-alpha RGBA `ColorMatrix` with premultiplied alpha preservation and `Amount` blending (`[0, 1]`). Build matrices with `IdentityColorMatrix`, `BrightnessColorMatrix`, `ContrastColorMatrix`, `SaturationColorMatrix`, `HueRotateColorMatrix`, `GrayscaleColorMatrix`, `SepiaColorMatrix`, `InvertColorMatrix`, compose them with `ColorMatrix.Mul`, and pack uniforms with `ColorMatrix.Uniforms()` or `UniformsWithAmount`.
- `ColorLUTEffect(lut)` grades RGB through either a 2D horizontal strip LUT (`N*N x N`, e.g. `256x16` or `1024x32`) or a square Hald CLUT (`L^3 x L^3`, e.g. `64x64` or `512x512`) with exact trilinear interpolation and `Intensity` blend (`[0, 1]`). Use `ValidateColorLUT`, `IdentityStripLUT`, and `IdentityHaldLUT` to validate or author LUT images; nil or invalid LUTs safely pass the frame through unchanged.

## Screen-reading distortion regions (`DistortionEffect`)

`postfx.NewDistortion` stores bounded `DistortRegion` values for shockwaves (`DistortRing`), heat haze (`DistortNoise`), normal-map refraction (`DistortNormal`), and water/mirror bands (`DistortMirror`). `Set` copies and caps regions deterministically without mutating simulation state.

`DistortionEffect(d)` actively consumes up to `MaxDistortionRegions` (16) regions in a single Kage pass with UV clamping and CPU `Reference` parity, interpreting `Center`, `Radius`, `Width`, and `Strength` in `InputSize()` frame pixels. Pass `d.Uniforms(timeSec)` each frame (and `d.Texture()` via `Textures` / `TexturesFunc` when normal maps change):

```go
dist := postfx.NewDistortion(4)
dist.Set([]postfx.DistortRegion{
	{Kind: postfx.DistortRing, Center: core.Point{X: 160, Y: 90}, Radius: 36, Width: 10, Strength: 6},
	{Kind: postfx.DistortMirror, Center: core.Point{X: 160, Y: 140}, Width: 40, Strength: 1.5},
})
chain := postfx.MustCompile(postfx.DistortionEffect(dist))
```
