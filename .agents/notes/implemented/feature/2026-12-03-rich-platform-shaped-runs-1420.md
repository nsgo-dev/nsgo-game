# Agent Note: Rich platform text shaped by runs, one placement per grapheme cluster

Status: implemented

## Problem

`LayoutRichPlatform` reordered each wrapped line rune by rune into visual order, measured every rune on its own with `MeasureText(string(rune))` and placed one `RichPlacement` per rune; `drawPlatformRichLayout` then glued adjacent placements back into spans in that visual order and handed them to `FillText`. The platform, which shapes and orders text itself, received a right-to-left word already reversed: Arabic came out reversed a second time with every letter in its isolated or wrong contextual form, Hebrew words read backwards, and per-glyph effects drew combining marks, Devanagari vowel signs and pieces of emoji sequences apart from their base (#1420). Nothing failed, so a game that passes its English tests ships garbled RTL dialogue.

## Decision

Platform rich text is shaped by the platform in runs, and its units are grapheme clusters.

- `l10n.BidiLevels(line, dir)` exposes the resolved embedding level of every rune of a line, from the same pass `VisualOrder` uses (refactored into `resolveBidiLevels` plus `orderBidiClusters`), and `l10n.ReorderLevels(levels)` applies rule L2 to items of uniform level, runes or runs.
- `shapePlatformLine` (`pkg/text/rich_shaping.go`) takes each wrapped line in logical order, splits it into runs of grapheme clusters sharing a platform font and a level, with inline icons as items of their own, and orders the items with `ReorderLevels`. Wrapping still happens first in logical order, so multi-line RTL text keeps its line order.
- A run's clusters are positioned by measuring its logical prefixes (`MeasureText(prefix)`), so the platform's shaping and kerning count; a right-to-left run measures from its right edge. Each `RichPlacement` of a platform layout is one cluster, its text in the new `RichPlacement.Text`; white space has no placement but stays inside its run.
- Drawing walks the runs, not the placements: consecutive visible clusters with the same color and text effects become one `FillText` of their logical text. A cluster with a per-glyph effect draws alone at its animated offset.
- On a line that mixes directions, every drawn span is wrapped in U+200E or U+200F matching its run, so a platform that takes the paragraph to be left to right still keeps a right-to-left run's neutral characters (a trailing `!`, an ellipsis) where the bidi pass put them. A pure left-to-right line draws unmarked text, as before.
- Where a span boundary cuts between two letters of a joining script (Arabic, Syriac, N'Ko, Mongolian, Mandaic, Adlam) that join, the span carries U+200D on that side. Whether they join follows their Unicode joining types (`ArabicShaping.txt`): the letter before the boundary must connect forward, which a right-joining letter (alef, dal, reh, waw, teh marbuta and the like) never does, and neither side may be non-joining (hamza). A joiner next to alef would draw the following letter in a connected form it does not have in the word. Go's `unicode` package and `go-text/typesetting` (whose table is internal) expose no joining type, so `rich_shaping.go` lists the right-joining and non-joining letters of those scripts; every other letter of them is dual-joining. A letter drawn alone for `[wave]`, cut off by a color change, or revealed by the typewriter before its next letter keeps the joined form it has in the whole word, so letters do not change shape as the typewriter advances.
- The typewriter's visible count is a logical cluster index, so a right-to-left run reveals its logical prefix, which sits at the run's right edge: RTL lines fill in from the right without code of their own.

Bitmap and SDF layouts keep the per-rune visual reordering of [Grapheme-safe rich text and RTL ordering](2026-11-29-rich-text-graphemes-rtl.md): they draw one glyph per rune, so their placements stay per rune, sharing a cluster's `Index`, with `Text` holding the single (possibly mirrored) rune.

## Remaining work in #1420

- Bitmap and SDF fonts: Arabic joining through presentation forms, and `game assets` baking those forms, done in [Bitmap and SDF fonts join Arabic through presentation forms](2026-12-04-bitmap-arabic-presentation-forms-1420.md).
- `DirectionAuto` per paragraph rather than per wrapped line, and `start`/`end` alignment that follows the base direction, done in [Per-paragraph auto direction and logical start/end alignment](2026-12-06-paragraph-direction-and-logical-align-1420.md).
- Before and after screenshots of Arabic and Hindi dialogue boxes.

## Alternatives considered

- **Keep reordering runes and pass the platform visual text**: needs no new API, and bitmap fonts already work that way. Rejected because no platform shapes text given in visual order: every shaper expects logical order, applies the bidi algorithm itself and joins letters by their logical neighbors, so visual text is reversed twice and loses its contextual forms.
- **Hand the platform whole lines and let it do bidi**: the simplest drawing and the best shaping. Rejected because rich text needs per-run fonts and colors, per-cluster positions for effects, link hit testing and the typewriter, and the platform's drawing API returns no glyph positions, so the layout must own the run order.
- **Shape in Go with HarfBuzz from `github.com/go-text/typesetting`**: exact glyph positions and the same shaping on every platform. Rejected because it needs the font files the platform draws with, which platform text does not have (it names system fonts by family), and drawing the shaped glyph IDs would bypass `FillText`.
- **Position clusters by measuring each alone and scaling to the run's width**: one short measurement per cluster instead of growing prefixes. Rejected because the issue asks for cumulative run measurement and an isolated Arabic letter's width differs from its joined form's, so positions inside a word would drift; prefix measurements are cached per drawing.
- **Insert bidi isolates (U+2067/U+2066 ... U+2069) instead of marks**: closer to the intent. Rejected because marks are older and supported by every platform shaper, and a run of uniform level needs only its direction asserted at both ends.

## Consequences

- Arabic, Hebrew, Devanagari, Thai and emoji sequences draw as the platform shapes them in rich text, the typewriter and per-glyph effects, and `Typewriter.DrawPlatform` reveals RTL lines from the right.
- A platform span now includes the spaces inside a run, so `"a b"` draws as one `FillText` rather than two; tests that matched span texts were updated (`TestDrawRichPlatformSpansAndIcons`).
- Laying out a run of n clusters measures n prefixes, O(n²) characters per run; dialogue lines are short and `core.Drawing` caches measurements, but very long single-style paragraphs cost more than the old per-rune measuring.
- Inline icons now draw before the text of their layout instead of interleaved with it, which only matters where an icon overlaps text.
- Without a platform text engine (`core.Drawing`'s fallback in tests), the zero width marks and joiners are never measured, because runs are measured without them; on a platform they are default-ignorable and draw nothing.
- `pkg/text/rich_shaping_test.go` covers Arabic, Hebrew with numbers and Latin, Devanagari and emoji under `[wave]`, color splits next to dual-joining, right-joining and non-joining letters, the typewriter in both directions and multi-line RTL; `pkg/l10n/rtl_test.go` checks `BidiLevels` and that `ReorderLevels` agrees with `VisualRuneOrder`.
