# Agent Note: Grapheme-safe rich text and RTL ordering

Status: implemented

## Problem

Rich text indexed one rune per revealable unit and laid out every line in
logical order. Combining marks and ZWJ emoji could be revealed or animated
separately, while Arabic and Hebrew lines were positioned in the wrong visual
order after wrapping.

## Decision

Rich layout assigns one stable index to each Unicode extended grapheme cluster
using `github.com/clipperhouse/uax29/v2/graphemes`. The typewriter uses those
indices, so one reveal step keeps a user-perceived character intact. Each
wrapped rich line is reordered after wrapping with `pkg/l10n`'s bidi ordering,
using an explicit `RichOptions.Direction` or per-paragraph first-strong-character
detection for `DirectionAuto` (see [Per-paragraph auto direction and logical start/end alignment](2026-12-06-paragraph-direction-and-logical-align-1420.md)). This token reordering now applies to bitmap and SDF layouts only: platform layouts hand the platform whole runs at one bidi level instead, as [Rich platform text shaped by runs](2026-12-03-rich-platform-shaped-runs-1420.md) describes.

Bitmap fonts use the same cluster indices and visual ordering. Glyph availability depends on the baked font; Arabic letters join through their presentation forms before the reordering, as [Bitmap and SDF fonts join Arabic through presentation forms](2026-12-04-bitmap-arabic-presentation-forms-1420.md) describes.

## Alternatives considered

- Reordering the source string before wrapping was rejected because it changes
  paragraph and line boundaries for multi-line RTL text.
- Making every `RichToken` store a cluster string was rejected because it would
  break callers that construct tokens with the existing `Rune` field. Stable
  shared indices preserve that API while keeping effects cluster-safe.

## Consequences

Rich typewriter reveals and per-glyph effects now operate on grapheme clusters,
and wrapped mixed-direction lines are visually ordered after line breaking.
The implementation adds the maintained UAX #29 dependency already present in
the module graph. Bitmap rendering still draws individual available glyphs,
so contextual shaping and presentation-form font baking require later work.

## Amendment: tokens follow the bidi permutation, not the reordered text

The first implementation reordered each line with `l10n.VisualOrder` and matched the result back to tokens by cluster text. That match is ambiguous when a line repeats a letter (the visually first copy took the logically first token's style and reveal index) and fails whenever `VisualOrder` changes the text, as it does by mirroring brackets or reversing the runes of a ZWJ sequence, in which case the line silently stayed in logical order. `pkg/l10n` now exports `VisualRuneOrder`, the logical rune index at each visual position from the same bidi pass as `VisualOrder`, and rich layout permutes tokens by it, takes each token's drawn rune from `VisualOrder` at its visual position (so mirrored brackets draw as `VisualOrder` does), keeps the tokens of one grapheme cluster together in logical order, and counts an inline icon as U+FFFC, a neutral.

Exposing embedding levels per run, as #1420 proposes, was not chosen for this fix (it was later added for platform shaping, see [Rich platform text shaped by runs](2026-12-03-rich-platform-shaped-runs-1420.md)): the callers only need the order, and a permutation computed by `pkg/l10n` keeps the reversal rules in one place.
