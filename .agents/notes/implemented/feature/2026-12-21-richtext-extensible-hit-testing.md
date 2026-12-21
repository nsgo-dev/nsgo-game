# Agent Note: Extensible rich-text markup, layout hit-testing, and interactive RichLabel

Status: implemented

## Problem

`pkg/text/rich.go` hardcoded a closed BBCode tag switch with no custom effect registry, leaving `EffectCustom` unreachable from markup, and lacked `[rainbow]`, `[pulse]`, `[bgcolor=...]`, per-paragraph `[left]`/`[center]`/`[right]`, `[indent]`, `[ul]`/`[ol]`/`[li]` lists, and `[table=cols]`/`[cell]` grids. `RichLayout` also had no geometry hit-testing for links or glyphs, which forced `gamewidget.RichLabel` to always activate link `0` on any click, measure unwrapped `PlainText()`, omit rendering options (`Icons`, `Elapsed`, `Align`, `Overrun`, `MaxLines`, `Effects`, bitmap/SDF fonts), and lack text selection or copy.

This builds directly on [rich-label-links](2026-11-29-rich-label-links-1417.md) and [rich-link-offsets](../bug-fix/2026-11-30-rich-link-offsets-one-parser.md), closing the per-link hit-testing, hover, and multi-link focus follow-ups deferred there.

## Decision

### Single extensible parser and block metadata (`pkg/text`)

- `ParseRichWith(src, ParseRichOptions)` is the single BBCode parser; `ParseRich(src)` delegates to `ParseRichWith(src, ParseRichOptions{})`.
- `ParseRichOptions.CustomEffects` maps case-insensitive tag names directly to `GlyphEffectFunc` and produces `EffectCustom` tokens with standard effect fields (`amp`, `freq`, `speed`, `seed`, `color`) plus arbitrary key=value attributes in `GlyphEffect.Params`. Built-in tags always take precedence over custom registrations; unknown, malformed, mismatched, or unclosed tags still fall back safely to literal text.
- `EffectRainbow` and `EffectPulse` extend `EffectKind` after `EffectCustom` with deterministic math in `EvalGlyphTransform`. When `[pulse]` omits `color=`, `resolvePlacementColor` modulates the active foreground color's alpha rather than overwriting its RGB channels.
- Unexported structural metadata on `RichToken` (`linkIndex`, `hasAlign`, `align`, `indent`, `isTableSep`) and `RichText.tables` (`richTableSpan`) preserves backwards compatibility for `RichStyle` comparisons and manual `RichText` construction while flowing alignment, indentation, lists, and tables through the existing UAX #14 wrapping, BiDi reordering, and Arabic shaping pipelines.
- List markers (`• `, `1. `) and table cell/row separators (`\t`, `\n` marked `isTableSep`) are emitted into `RichText.Tokens` so `PlainText()` and `RichText.Links` rune offsets stay exact and copy-to-clipboard yields clean plain text, while `Typewriter` and layout skip `isTableSep` units.

### Unified layout hit-testing and SDF rich rendering (`pkg/text`)

- `LayoutRich`, `LayoutRichPlatform`, and `LayoutRichSDF` record per-line background rectangles (`bgRects`), merged per-line visual link rectangles (`linkRects`, covering spaces and inline icons inside links), and grapheme-aligned hit cells (`glyphCells` with plain-text `[runeStart, runeEnd)` and RTL flags).
- `RichLayout` exposes `LinkBounds(index)`, `LinkAt(pos)`, `GlyphAt(pos)`, `CaretAt(pos)`, and `SelectionBounds(start, end)` in layout-local coordinates, handling wrapped links, bidirectional splits, grapheme clusters, and table cells uniformly across bitmap, SDF, and platform text.

### Interactive, width-constrained `RichLabel` (`pkg/gameui/gamewidget`)

- `RichLabel` implements `measureForWidth` and `heightForWidth` using the same `RichLayout` pipeline (`BitmapFont`, `SDFFont`, or `LayoutRichPlatform` with `theme.drawing` or a headless `&core.Drawing{}` fallback) so wrapped height, `[scale]`, `[icon]`, lists, and tables measure accurately inside `VBox` and `Scroll`.
- `RichLabel` caches its last `RichLayout` and draw origin during `layout` and `draw` so pointer hit-testing works immediately after `Root.Layout` as well as after `Root.Draw`.
- `Root` dispatches per-link hover (`OnLinkHover`), per-link press/release activation, and non-link click ignoring for `*RichLabel`. `FocusNext`, `FocusPrev`, and `MoveFocus` step `RichLabel.FocusedLink` through all links before leaving the widget, and `Root.Activate` activates `Links[FocusedLink]`.
- When `Selectable` is true, `RichLabel` becomes focusable even without links, captures pointer drag-selection via `Root.selectingRich` (cancelling link activation once drag crosses a grapheme boundary), renders selection highlights behind text, and handles `Ctrl/Cmd+C`, `Ctrl/Cmd+A`, and `Escape` in `Root.OnKeyDown`.

## Alternatives considered

- **Separate block AST outside `RichText.Tokens`**: Modeling paragraphs, lists, and tables as a separate tree would avoid `isTableSep` and per-token alignment metadata, but `PlainText()`, `Runs()`, `Typewriter`, and `RichText.Links` all operate over `RichText.Tokens`. Keeping one flat token stream with side-table spans (`tables`) keeps `PlainText()` and link rune offsets consistent without duplicating traversal logic.
- **One synthetic child widget per link inside `RichLabel`**: Exposing each link as a sub-widget would reuse `Root`'s widget-level focus and hover automatically, but wrapped links span multiple non-rectangular boxes and would bloat the widget tree on every relayout or resize. Tracking `FocusedLink` and `hoveredLinkOne` on `RichLabel` with `RichLayout.LinkBounds`/`LinkAt` handles multi-line and BiDi-split links directly.
- **Factory interface for `ParseRichOptions.CustomEffects`**: Introducing a new custom effect interface would allow stateful factories, but `GlyphEffectFunc` already exists in `pkg/text` and enforces deterministic stateless evaluation from `(effect, glyphIndex, elapsed)`. Reusing `GlyphEffectFunc` keeps the API surface small and deterministic.

## Consequences

- **Benefits**: Games can author custom animated BBCode tags, highlights, aligned paragraphs, lists, and wrapped tables with UAX #14 and BiDi support; multi-link `RichLabel` widgets accurately hover, click, and keyboard-cycle distinct links, measure wrapped height inside `VBox`/`Scroll`, render with bitmap/SDF/platform fonts and icons, and support grapheme-safe selection and clipboard copy.
- **Costs**: `RichLayout` carries extra geometry slices (`bgRects`, `linkRects`, `glyphCells`) proportional to laid-out tokens, and `RichLabel.layout` runs rich layout once per layout pass (in addition to `draw` when platform font metrics differ from headless fallback). Screen YAML validation for `rich_label` remains intentionally unchanged until a separate schema update opts new YAML fields in.
