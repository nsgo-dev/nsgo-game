# Agent Note: 2D typographic layout and gradient fills in pkg/text and gamewidget

Status: implemented

## Problem

`pkg/text` already supported UAX #14 line breaking, UAX #29 graphemes, UAX #9 BiDi, text effects, and overrun ellipsis, but lacked five 2D typographic capabilities needed by localized HUDs, lore books, stat sheets, arcade banners, and CJK visual novels:

1. `AlignJustify` for flushing non-final wrapped lines while keeping paragraph-final lines aligned to `AlignStart`.
2. 2D `FitToBox` auto-shrink (`MaxHeight`, `FitToBox`, `MinScale`) with `Overrun` fallback across `Options`, `SDFOptions`, `PlatformStyle`, `RichOptions`, and `gamewidget.Label`/`Button`/`RichLabel`.
3. Tab stops (`TabWidth`, `TabStops`) instead of dropping `'\t'` as a zero-width missing glyph.
4. Multi-stop linear `TextGradient` fills across BMFont, SDF, platform, and rich text.
5. `WritingVerticalRL` top-to-bottom, right-to-left vertical CJK column layout.

This extends [paragraph-direction-and-logical-align](2026-12-06-paragraph-direction-and-logical-align-1420.md), [text-effects-contract](2026-11-29-text-effects-contract.md), and [richtext-extensible-hit-testing](2026-12-21-richtext-extensible-hit-testing.md) while keeping `pkg/gameui` forwarding intact.

## Decision

### Soft-break tracking and justification (`pkg/text`)

- `LineLayout` records `lineSoftBreak []bool` (and `wrappedRichLine` records `softBreak bool`), true only when a line ends at an automatic soft wrap and false on mandatory breaks, paragraph ends, single lines, and overrun-truncated lines.
- `AlignJustify` distributes `MaxWidth - lineW` across interior ASCII spaces on soft-wrapped lines (leaving any prefix up to the last `'\t'` untouched so explicit tab stops never drift); when a soft-wrapped line has no interior spaces, leftover width distributes across inter-character/cluster gaps adjacent to CJK runes (`isCJKJustifyRune`). Non-justifiable lines fall back to `AlignStart` per paragraph BiDi direction.
- `LayoutRich` and `LayoutRichPlatform` apply justified offsets before emitting `Placements`, `glyphCells`, `linkRects`, and `bgRects` (splitting platform runs at justified gaps while keeping words shaped whole), so `GlyphAt`, `CaretAt`, `SelectionBounds`, and `LinkAt` stay consistent with drawn text.

### Deterministic 2D `FitToBox` auto-shrink (`pkg/text`, `pkg/gameui/gamewidget`)

- `fitBoxScale` runs a fixed 20-iteration binary search over `[resolveFitMinScale(baseScale, minScale), baseScale]` (defaulting invalid or non-positive `MinScale` to `0.1 * baseScale`, clamping `MinScale > baseScale` to `baseScale`, and skipping non-finite or unbounded boxes).
- Probe measurements disable `Overrun` so overflowing text shrinks before truncating; the final layout runs at the resolved scale with the caller's `Overrun` and height-derived line cap (`effectiveCapLines`), falling back cleanly to `Overrun` at `MinScale`.
- `LineSpacing`, `TabWidth`, and `TabStops` scale by the shrink ratio `bestScale / baseScale` during `FitToBox` so layout height and width shrink monotonically.
- `gamewidget.Label`, `Button`, `RichLabel`, and `TextDrawParams` expose `MaxHeight`, `FitToBox`, and `MinScale` directly on the existing aliased types in `pkg/gameui/forward.go`.

### Tab stops, premultiplied-safe gradients, and vertical CJK (`pkg/text`)

- `nextTabStop` selects the smallest positive explicit `TabStops` entry strictly greater than `pen`, falling back to repeating multiples of `TabWidth` or `4 * spaceAdvance` beyond the last stop, and never logs `'\t'` as a missing glyph.
- `TextGradient` clamps and stable-sorts stops on a normalized copy without mutating caller slices, interpolates channels in premultiplied-alpha space (preventing dark fringes when fading to transparent while guaranteeing `R, G, B <= A`), and projects coordinates along `Angle` degrees clockwise from top-to-bottom (`0` vertical, `90` horizontal).
  - BMFont rasterizes per-pixel gradient glyphs into a bounded cache on `bitmapDrawCache`; URI-only pages fall back to center-sampled tinting.
  - `SDFFont` resolves gradient fills per pixel inside `resolveGradient` over the SDF outline and caches them in the existing `SDFFont` LRU byte-bounded cache.
  - `DrawPlatform` and `DrawRichPlatform` emit `core.CanvasLinear` via `core.Drawing.SetFillGradient`.
- `WritingVerticalRL` reuses `LayoutLines` / `layoutRichLines` with `MaxWidth: MaxHeight` so vertical columns inherit UAX #14 wrapping, CJK kinsoku rules, `MaxLines` (column cap), `Overrun`, and `AlignJustify`. Columns progress right-to-left (`verticalColumnX`), substituting Unicode Vertical Forms (`U+FE10`–`U+FE44`) when present in bitmap/SDF fonts and rotating horizontal brackets/dashes 90° clockwise (`GlyphPlacement.Rotated`, `RichPlacement.Rotated`, `platformRun.rotated`) otherwise.

## Alternatives considered

- **Post-hoc horizontal scaling transform on `core.Drawing` for `FitToBox`**: Wrapping `Draw` in `d.Scale(s, s)` would avoid re-laying out text during binary search, but it would shrink line wrap widths incorrectly for multi-line wrapped text, desynchronize `Measure`/`Layout` from `Draw`, and blur bitmap/SDF text instead of resolving SDF glyphs at their true drawn scale. Binary-searching layout scale keeps `Measure`, `Layout`, `Draw`, and SDF resolution in agreement.
- **Per-glyph solid color approximation for BMFont/SDF `TextGradient`**: Sampling one color per glyph is cheaper than per-pixel modulation, but vertical gradients (the primary arcade title/score use case) become flat horizontal bands across a single line. Per-pixel modulation with bounded quantized caching produces smooth vertical and angled gradients without unbounded per-frame allocations.
- **Separate vertical line-breaker for `WritingVerticalRL`**: Writing a standalone vertical column breaker would duplicate UAX #14 kinsoku, soft-hyphen, grapheme, and overrun logic. Passing vertical column advance as the measurer into `LayoutLines` / `layoutRichLines` with `MaxWidth: MaxHeight` reuses the entire conformance-tested Unicode line-breaking engine.

## Consequences

- **Benefits**: Consistent 2D justification, auto-shrink, tab stops, gradient fills, and vertical CJK typography across all four `pkg/text` backends plus `gameui` `Label`/`Button`/`RichLabel`, with deterministic layout and zero-allocation fast path preserved for unmodified horizontal ASCII bitmap draws.
- **Costs**: `FitToBox` performs up to 22 layout probes when text overflows; `SDFFont` `glyphKey` adds 20 bytes for gradient cache identity; gradient-filled bitmap glyphs bypass `sprite.Batch` in favor of cached per-glyph images. Screen YAML schema remains unchanged until a dedicated schema PR opts new YAML fields in.
