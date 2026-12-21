---
title: text
description: Draw bitmap, SDF and platform text inside the game view.
group: Core Concepts
order: 32
---

`game/text` renders AngelCode BMFont bitmap fonts through `sprite.Batch` (with kerning, word wrapping, and alignment), signed-distance-field fonts that stay sharp at any size, on the screen or in 3D world space, and platform-rendered Unicode/CJK text through `core.Drawing.FillText`.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/text"
```

## Bitmap fonts (AngelCode BMFont)

`LoadBMFont` and `LoadBMFontImage` parse AngelCode BMFont `.fnt` files in both **plain-text** and **XML** formats, building one `*sprite.Atlas` per texture page and indexing glyph metrics and kerning pairs. `game assets` bakes such a font from a TrueType or OpenType file, or from a folder of PNG glyph images such as score digits or damage numbers, with a font target ([Command Line](cli.md#assets)):

```go
//go:embed resources/pixel.fnt
var pixelFNT []byte

// Single-page font shortcut:
font, err := text.LoadBMFontImage(core.Src("asset:pixel_0.png"), pixelFNT)
if err != nil {
	return err
}

// Multi-page font:
multiFont, err := text.LoadBMFont(multiFNT, func(id int, file string) core.ImageSource {
	return core.Src("asset:fonts/" + file)
})
```

### Drawing, wrapping, and alignment

Draw bitmap text inside `core.Canvas.Draw` with `font.Draw(d, s, x, y, opts)`:

```go
font.Draw(d, "PRESS START TO CONTINUE", 160, 120, text.Options{
	MaxWidth:    200,
	Align:       text.AlignCenter,
	Scale:       1,
	Alpha:       0.95,
	LineSpacing: 2,
	Z:           10,
})
```

`Options` fields (its zero value draws left-aligned at scale `1`, full opacity, no wrapping):

| Field | Behavior |
| --- | --- |
| `MaxWidth` | When `> 0`, wraps lines to fit within `MaxWidth` points and aligns `AlignCenter`/`AlignRight`/`AlignStart`/`AlignEnd`/`AlignJustify` inside `[x, x+MaxWidth]`. When `<= 0`, aligns relative to `x` directly (centered at `x`, or right edge at `x`). |
| `MaxHeight`, `FitToBox`, `MinScale` | When `FitToBox` is true and `MaxWidth > 0` or `MaxHeight > 0`, deterministically scales overflowing text down within `[MinScale, Scale]` to fit the box, falling back to `Overrun` at `MinScale` (`MinScale <= 0` defaults to 10% of `Scale`). |
| `Align` | `AlignLeft` (default), `AlignCenter`, `AlignRight`, `AlignStart` (left in LTR, right in RTL), `AlignEnd` (right in LTR, left in RTL), or `AlignJustify` (flushes both margins on non-final wrapped lines across spaces or CJK character gaps while keeping final lines aligned to `AlignStart`). |
| `TabWidth`, `TabStops` | Advances `'\t'` to the next explicit stop in `TabStops`, or the next multiple of `TabWidth` (defaulting to four space widths), consistently across measure, wrap, layout, and draw. |
| `Gradient` | Optional `*TextGradient` (`VerticalGradient`, `HorizontalGradient`, `LinearGradient`) applying a multi-stop linear fill across the text block or per line (`PerLine`). |
| `WritingMode` | `WritingHorizontal` (default) or `WritingVerticalRL` (top-to-bottom, right-to-left vertical CJK columns wrapping against `MaxHeight` with vertical punctuation forms or 90° clockwise rotation). |
| `Scale` | Multiplies glyph positions and sizes (`0` means `1`; negative draws nothing). |
| `Alpha` | Opacity in `[0, 1]` (`0` means `1`; negative draws nothing). |
| `LineSpacing` | Extra vertical spacing between lines, in points. |
| `Z` | Passed to each glyph sprite in the underlying `sprite.Batch`. |

### Measuring and custom glyph effects

Use `font.Measure(s, opts)` to compute bounding `core.Size` for speech bubbles or layout boxes, `font.Kerning(a, b)` for kerning offsets, and `font.Layout(s, x, y, opts)` to get exact `[]GlyphPlacement` positions for custom effects (such as typewriter reveals or wavy text):

```go
size := font.Measure(dialogue, text.Options{MaxWidth: 220})
placements := font.Layout(dialogue, boxX, boxY, text.Options{MaxWidth: 220})
for i, g := range placements {
	if i >= visibleChars {
		break
	}
	_ = g // g.Rune, g.Glyph, g.X, g.Y, g.W, g.H, g.Line
}
```

### Reporting missing glyphs

When `Draw`, `Layout`, `Measure`, or rich-text layout encounters a rune the font has no glyph for, it skips that rune. In debug builds (everything except `-tags release`), call `text.SetLogMissingGlyphs(true)` to log each skipped rune once per rune and font, and optionally install a custom callback with `text.SetMissingGlyphLogger(fn)`. Both functions compile to no-ops under `-tags release` (`text.LogMissingGlyphsEnabled()` returns `false`). To inspect coverage directly, call `font.MissingRunes(s)` (or `sdfFont.MissingRunes(s)`), which returns the sorted, deduplicated non-control runes in `s` that the font lacks.

For localized bitmap fonts, configure `charsFrom` and `charsFile` on the font target in `game.yaml` so `go tool game assets` bakes the characters used by your string tables and `go tool game check` flags any undrawable localized string ([Command Line](cli.md#assets)).

## Signed-distance-field fonts

A bitmap font is sharp only at the size it was drawn at; stretched, its edges blur. An `SDFFont` keeps a distance field instead (how far each atlas pixel is from the glyph's outline), and each glyph is resolved from it at the size it is drawn at, so its edge is one pixel wide at any size: right for text that zooms, labels in a 3D world and damage numbers that fly toward the camera.

`LoadSDFFont` and `LoadSDFFontImage` read the forms the common generators write, as they write them:

- [msdf-atlas-gen](https://github.com/Chlumsky/msdf-atlas-gen)'s JSON (`-json`, with `-charset` so glyphs are named by code point);
- AngelCode BMFont in plain text, XML or JSON with a `distanceField` record, as [msdf-bmfont-xml](https://github.com/soimy/msdf-bmfont-xml) writes.

The field type (`sdf`, `psdf`, `msdf` or `mtsdf`), the distance range and, for msdf-atlas-gen, the range's middle (`distanceRangeMiddle`, for an asymmetric `-apxrange`) and the atlas's `yOrigin` (either `bottom` or `top`) come from the file. A multi-channel field keeps corners sharp; an `mtsdf` atlas also gives outlines round corners. The loader reads the distance out of the decoded page images, so it takes `image.Image`s rather than `core.ImageSource`s:

```go
//go:embed fonts/title.json fonts/title.png
var fontFiles embed.FS

data, _ := fontFiles.ReadFile("fonts/title.json")
pngData, _ := fontFiles.ReadFile("fonts/title.png")
img, err := png.Decode(bytes.NewReader(pngData))
if err != nil {
	return err
}
font, err := text.LoadSDFFontImage(img, data)
```

`font.Draw(d, s, x, y, opts)`, `font.Measure` and `font.Layout` work as a bitmap font's do, with `SDFOptions`:

| Field | Behavior |
| --- | --- |
| `Size` | Em size in points (`0` means the font's own `Size`, the atlas's pixels an em). |
| `MaxWidth`, `Align` | Wrapping and alignment, as `Options`'s. |
| `LineSpacing` | Extra space between lines, in ems. |
| `Color` | Fill color (`0` means opaque white). |
| `Alpha` | Opacity (`0` means `1`, negative draws nothing). It is applied when drawing, so a fading label reuses its resolved glyphs. |
| `Outline`, `OutlineColor` | An outline around each glyph, its width in ems, up to the field's reach (`DistanceRange/2 - DistanceRangeMiddle` atlas pixels). |
| `PixelScale` | Device pixels a point covers, so glyphs are resolved at the screen's density (`0` means `1`). |

NSGo's `core.Drawing` has no per-draw shader, so the threshold runs on the CPU: a glyph is resolved once per size step (sizes 2% apart share one) and color, kept in a cache bounded by `SDFFont.CacheBytes` (16 MiB by default; `CachedGlyphs` and `ClearCache` inspect and empty it), and drawn as an image. A glyph image is at most 1024 pixels a side. The font's exported fields (metrics, glyphs, kernings and field settings) are read on every call, so they can be changed after loading; a changed glyph or field setting resolves its glyphs afresh. An `SDFFont` is not safe for concurrent use; draw with it from the canvas's `Draw`.

`GenerateSDF` converts a deterministic alpha mask into a single-channel signed-distance field for generated font atlases. The range is explicit and output bytes are stable across runs.

### Dynamic runtime TTF/OTF SDF fonts (`DynamicSDFFont`)

When shipping CJK, Arabic, or user-generated text without pre-baking every glyph offline, use `NewDynamicSDFFont(fontData, cfg)` to rasterize TrueType/OpenType glyphs lazily in pure Go into bounded square SDF atlas pages:

```go
df, err := text.NewDynamicSDFFont(ttfBytes, text.DynamicSDFConfig{
	GlyphSize: 48,
	Spread:    8,
	PageSize:  512,
	MaxPages:  4,
	Fallbacks: [][]byte{cjkTTFBytes},
})
if err != nil {
	return err
}
df.Draw(d, "Score: 1200 中文", 24, 24, text.SDFOptions{Size: 28, Color: core.RGB(0xffffff)})
```

- **Lazy growth, kerning, and shaping**: `Measure`, `Layout`, `Draw`, `LayoutWorld`, `DrawWorld`, `AppendWorldQuads`, and rich-text layout/draw lazily rasterize missing runes, query and cache `sfnt.Font.Kern` pairs, walk `Fallbacks` / `AddFallback` when the primary font lacks a glyph (optionally falling back to `.notdef` via `FallbackNotdef`), and pre-populate Arabic presentation forms and lam-alef ligatures for the shared Arabic/RTL shaper.
- **Bounded LRU eviction and page revisions**: glyphs pack into square pages via a deterministic shelf packer up to `MaxPages`; when full, the least-recently-used page is evicted and cleared, its `PageRevision` and `PageImageSource` `Version` advance, and evicted runes re-rasterize seamlessly on demand.
- **Shared `*SDFFont` view and concurrency**: `DynamicSDFFont` is safe for concurrent use, and `df.SDFFont()` returns a `*SDFFont` backed by `df` so `RichOptions` and `scenemodel.Label3D` use it directly. `render3d.GPUSDFTextAtlas` uploads one snapshot of a page, so warm the text with `EnsureString` before creating it, and create a new atlas when `PageRevision` changes or `PageCount` grows.

## Text in 3D world space

`font.DrawWorld(d, view, viewport, t)` draws a `WorldText` through a `text.WorldView` into a canvas, with `viewport` the camera's view in the canvas's points (as `render3d.ProjectSegment`'s). A `WorldView` carries the camera's view-projection and projection matrices, position, forward direction and whether it is orthographic, so `text` links no 3D package; `render3d.TextView(cam)` builds one from a `scene3d.Camera`:

```go
view := render3d.TextView(cam)

// A damage number that faces the camera and shrinks with distance.
font.DrawWorld(d, view, viewport, text.WorldText{
	Text:    "128",
	Pos:     enemy.Pos.Add(math3d.Vec3{Y: 2}),
	Size:    0.5, // world units an em
	AnchorX: 0.5, AnchorY: 1, // bottom middle at Pos
	Options: text.SDFOptions{Color: core.RGB(0xffd23f), Outline: 0.08, OutlineColor: core.RGB(0x000000), Alpha: fade, PixelScale: 2},
})

// A sign fixed on a wall, read from the wall's front only.
font.DrawWorld(d, view, viewport, text.WorldText{
	Text:         "ARMORY",
	Pos:          math3d.Vec3{X: 4, Y: 3},
	Facing:       text.FacingFixed,
	Rot:          math3d.QuatFromAxisAngle(math3d.Vec3Up(), -math.Pi/2),
	Size:         0.6,
	CullBackFace: true,
})
```

| Field | Behavior |
| --- | --- |
| `Facing` | `FacingBillboard` (default) turns the text to face the camera, upright on the screen. `FacingFixed` lays it in the plane `Rot` sets: lines along `Rot`'s +X, glyphs up its +Y, read from +Z (the zero `Quat` is the identity). |
| `Size` | Em size in world units, so the text shrinks with distance. |
| `ScreenSize` | For a billboard, an em of this many points at any distance, in place of `Size`. |
| `AnchorX`, `AnchorY` | The point of the text's box at `Pos`, as fractions from its top left. |
| `CullBackFace` | Hides fixed text seen from behind; without it, it is drawn mirrored. |
| `Options` | Color, outline, alignment, opacity and pixel density; `MaxWidth` is in world units (in points with `ScreenSize`), and `Size` is ignored. |

A billboard is hidden when its anchor is behind the camera or past the far plane. Fixed text is hidden glyph by glyph, so a long sign the camera stands beside keeps the glyphs in view. Each fixed glyph is drawn with the affine transform closest to the perspective at its center, and every glyph is resolved at the scale it covers on the screen, so text stays sharp from up close to far away.

To draw overlapping labels back to front in a 2D overlay, lay each out with `font.LayoutWorld`, sort the `WorldLayout`s by `Depth` (highest first) and draw them with `font.DrawLayout`. `Depth` is the anchor's, or, for fixed text whose anchor is behind the camera or past the far plane, the mean of its visible glyphs' centers.

For depth-tested 3D GPU text (occluded cleanly behind walls and geometry), call `font.AppendWorldQuads(dst, view, t)` to emit `WorldQuad` records carrying each glyph's anchor, size, quad-relative pivot, atlas UV rectangle, fill color, outline color, normalized outline width, drop shadow, facing, and `FixedSize` flag, and upload the font's distance-field pages via `font.PageCount`, `font.PageSize`, and `font.PageImage` into `render3d.GPUSDFTextAtlas` and `render3d.GPUSDFTextBatch` (or wrap them with `render3d.Label3D`). `DrawWorld` remains available for 2D overlays.

## Platform text with DrawPlatform

For localized prose, CJK/RTL scripts, or crisp vector labels drawn inside the game canvas, use `DrawPlatform` and `MeasurePlatform`. They draw via `core.Drawing.FillText` under the canvas's active transform (so they scale cleanly with `screen.Viewport` or `tilemap.Camera`) and wrap paint state in `Save`/`Restore`:

```go
style := text.PlatformStyle{
	Font:        core.Font{Size: 14, Weight: core.FontWeightBold},
	Color:       core.RGB(0xf8fafc),
	Align:       text.AlignCenter,
	MaxWidth:    240,
	LineSpacing: 4,
}

boxSize := text.MeasurePlatform(d, "Victory! 胜利！", style)
text.DrawPlatform(d, "Victory! 胜利！", 40, 24, style)
_ = boxSize
```

`PlatformStyle` supports `Font`, `Color` (`0` keeps the drawing's current fill color), `Alpha` (`0` means `1`), `Align`, `Baseline` (defaults to `core.BaselineAlphabetic`), `MaxWidth`, `LineHeight` (`<= 0` uses `d.TextMetrics`), `LineSpacing`, `LineHeightScale` (a multiple of the line height; with `core.BaselineTop` half the added height sits above each line), and `LetterSpacing` (points between adjacent grapheme clusters, scaled by `FitToBox`, leaving tab stops and joined letters of cursive scripts such as Arabic alone; `LetterSpacingGaps(line)` counts the gaps it widens, for a custom measurer to match).

## Rich text, grapheme clusters, and RTL

Rich text layout and typewriter reveal treat Unicode extended grapheme clusters as one visible unit. Combining marks, emoji modifiers, flags, and ZWJ emoji therefore stay attached to their base text. `GraphemeClusters` exposes the same segmentation for custom reveal or animation code.

Set `RichOptions.Direction` (or `Options.Direction`, `SDFOptions.Direction`, `PlatformStyle.Direction`) to `DirectionLTR`, `DirectionRTL`, or `DirectionAuto` (the default, which resolves each paragraph's base direction from its first strong character per UAX #9 rules P2/P3, so wrapped continuation lines keep their paragraph's direction). Lines wrap in logical order and keep their order top to bottom; the Unicode bidirectional rules then order each line on its own, while cluster indices stay stable for typewriter limits and per-cluster effects. Use `AlignStart` and `AlignEnd` to align each line to the start or end edge of its paragraph's base direction (left/right in LTR, right/left in RTL).

`LayoutRichPlatform` and `DrawRichPlatform` hand the platform whole runs: on each line, the clusters that share a font and a bidirectional level, in logical order, so the platform joins Arabic letters, forms Devanagari and Thai syllables and draws emoji sequences. A run is split only where its color or effects change, and a cluster with `[wave]`, `[shake]` or another per-glyph effect draws on its own with zero width joiners on the sides where it joins its neighbors, so an Arabic letter keeps its joined form while it moves. Each `RichPlacement` of a platform layout is one cluster, with the cluster in `Text` and its position measured from the run's logical prefixes; a bitmap or SDF layout, which draws glyph by glyph, still places one rune per placement. The typewriter reveals clusters in logical order, so a right-to-left line fills in from the right.

`LayoutRichSDF` and `DrawRichSDF` lay out and render rich text with pre-baked `*SDFFont` or `df.SDFFont()` from a `*DynamicSDFFont`. Setting `RichOptions.SDFFont` (alongside optional `SDFBoldFont`, `SDFItalicFont`, `SDFBoldItalicFont`, `SDFSize`, and `SDFPixelScale`) also lets `MeasureRich`, `DrawRich`, and `Typewriter.Draw` (or `Typewriter.DrawSDF`) render `[color]`, `[scale]`, `[b]`, `[i]`, `[outline]`, `[shadow]`, `[wave]`, `[shake]`, and `[icon]` directly with SDF fonts when the bitmap `*Font` argument is nil.

Bitmap and SDF fonts draw one glyph per character, so they join Arabic letters through the presentation forms Unicode encodes for them (Arabic Presentation Forms-A and -B). Before ordering a wrapped line, `Draw`, `Layout`, `Measure` and `LayoutRich` replace each Arabic letter with its isolated, final, initial or medial form, and a lam followed by an alef with their ligature, when the font has those glyphs; the placement's `Rune` is then the form, and a ligature is placed at the lam's reveal index with nothing at the alef's. Marks between letters do not break joining, letters join across `[color]` and other tags, and the last letter of a line draws unjoined. A letter whose final, initial or medial forms the font lacks draws as before and joins neither neighbor. `go tool game assets` bakes the forms into a font whose characters include Arabic letters ([Command Line](cli.md#assets)); for a pre-baked SDF font, include the forms that `text.ArabicPresentationForms(chars)` lists in its generator's character set (`DynamicSDFFont` rasterizes them on demand). Devanagari, Thai and other scripts whose syllables need shaping still draw correctly only as platform text.

## Text effects

`TextEffects` is the shared style value carried by bitmap (`Options.Effects`), signed-distance-field (`SDFOptions.Effects`), platform (`PlatformStyle.Effects`) and rich text (`RichOptions.Effects` and `RichStyle.Effects`):

- `Outline` (in points) and `OutlineColor` draw an outline around each glyph. Bitmap fonts stamp and cache per-glyph outline silhouettes so unchanged text draws with zero per-frame allocations; platform text strokes via `core.Drawing.StrokeText` with round joins before `FillText`; `SDFFont` converts `Effects.Outline` from points to ems when `SDFOptions.Outline` is 0.
- `Shadow` (offset in points), `ShadowColor` and `ShadowBlur` (platform text only; bitmap and SDF shadows are hard) draw a drop shadow behind the text.
- `Underline` and `Strike` draw horizontal lines derived from the font's baseline, ascent and descent metrics.

Rich text markup supports the same effects as inline tags:

- `[outline=2 color=#000]...[/outline]` — outline width in points and optional CSS/hex color (defaults to black).
- `[shadow=1,1 color=#0008]...[/shadow]` — drop shadow `dx,dy` offset in points, optional `color` and optional `blur` radius.
- `[u]...[/u]` — underline.
- `[s]...[/s]` — strikethrough.

Malformed, unknown, or unclosed tags are refused as markup and emitted verbatim as plain text.

## Wrapping, Unicode line breaking, and overrun

Bitmap (`Options`), signed-distance-field (`SDFOptions`), platform (`PlatformStyle`), and rich text (`RichOptions`) layouts all share Unicode UAX #14 line breaking backed by `github.com/go-text/typesetting/segmenter`:

- **`Wrap`**: `WrapWordSmart` (the default when `MaxWidth > 0`) breaks at UAX #14 opportunities and splits only oversized unbreakable words by extended grapheme cluster; `WrapWord` never splits inside an unbreakable word; `WrapArbitrary` breaks at any grapheme cluster boundary; `WrapNone` disables automatic wrapping and keeps one line per paragraph.
- **CJK kinsoku (`LineBreak`)**: `LineBreakStrict` (default) enforces Unicode UAX #14 strict rules so closing punctuation (`。`, `、`, `」`, `）`, `！`, `？`), Japanese small kana (`っ`, `ゃ`, `ゅ`, `ょ`), and prolonged sound marks (`ー`) never start a line and opening brackets (`「`, `（`) never end a line. `LineBreakNormal` relaxes conditional Japanese starters (small kana and `ー`) while keeping closing/opening punctuation prohibited.
- **Soft hyphens, NBSP, and Southeast Asian scripts**: non-breaking spaces (`U+00A0`) and word joiners (`U+2060`) keep tokens glued together; soft hyphens (`U+00AD`) remain hidden unless a soft break occurs after them, where they render as `-`; continuous Thai, Lao, Khmer, and Myanmar runs break along orthographic syllable boundaries without detaching combining marks or leading vowels.
- **`Overrun` and `MaxLines`**: cap visible lines with `MaxLines` (`> 0`) and control truncation with `OverrunClip`, `OverrunEllipsis`, or `OverrunWordEllipsis` (default `OverrunNone` leaves lines uncut). Bitmap and SDF fonts append `…` when the font defines `U+2026` and fall back to `...` otherwise; platform text uses `…`. Right-to-left lines (`DirectionRTL` or `DirectionAuto` with RTL text) reorder after truncation so the ellipsis sits at the visual left edge.
- **Standalone helpers**: call `LayoutLines` to run the shared UAX #14 wrapping, line-cap, and overrun engine with any width measurer, `LineBreakOpportunities` to query UAX #14 byte offsets directly, or `BreakLines` and `Ellipsize` for simple rune-count limits.

## Justification, fit-to-box, tab stops, gradient fills, and vertical CJK layout

Bitmap (`Options`), SDF (`SDFOptions`), platform (`PlatformStyle`), and rich text (`RichOptions`, plus `[justify]...[/justify]`) share five typographic upgrades (with `MaxHeight`, `FitToBox`, and `MinScale` also exposed on `gameui.Label`, `gameui.Button`, and `gameui.RichLabel`):

- **`AlignJustify`**: distributes leftover width on non-final soft-wrapped lines across interior spaces (and inter-character CJK gaps when spaceless), while keeping final paragraph lines, explicit newlines, and single-line text aligned to `AlignStart` per BiDi direction.
- **2D fit-to-box auto-shrink (`FitToBox`, `MaxHeight`, `MinScale`)**: deterministically binary-searches scale down within `[MinScale, Scale]` (or `[MinScale, 1]` of `Size`/`Font.Size`) to fit `(MaxWidth, MaxHeight)`, falling back to `Overrun` at `MinScale`.
- **Tab stops (`TabWidth`, `TabStops`)**: expands `'\t'` to explicit column stops or fixed repeating intervals consistently across measurement, wrapping, rich-text hit-testing, and rendering.
- **Gradient fills (`TextGradient`)**: samples clamped multi-stop linear gradients in premultiplied-alpha-safe space across BMFont, SDF (composited over outlines), platform (`core.CanvasLinear`), and rich text (respecting per-token `[color=...]` overrides).
- **Vertical CJK (`WritingVerticalRL`)**: flows columns top-to-bottom, right-to-left, wrapping against `MaxHeight` with UAX #14 kinsoku rules, using vertical presentation forms when available in bitmap/SDF fonts or rotating horizontal brackets and dashes 90° clockwise.
