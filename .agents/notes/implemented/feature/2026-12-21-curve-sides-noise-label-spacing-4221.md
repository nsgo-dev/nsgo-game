# Agent Note: Per-side curve extrapolation, curve noise, extra easings and label spacing

Status: implemented

## Problem

External tools that write NSGo Game resources (Blender-style F-curves, Unity and Unreal curves, font tooling) compare NSGo Game's evaluation with their own and bake keys wherever a resource cannot say the same thing (#4221). Four gaps forced baking: no `quart`, `quint` or `circ` easings; one `extrapolate` mode for both ends with no repetition limit; seeded noise only on animation tracks, not on a standalone `Curve`; and no line height or letter spacing in `labelStyle`. Baked keys cannot be retuned, grow files, and do not round-trip.

## Decision

- `interp` adds `quart_*`, `quint_*` and `circ_*` beside the existing families. The `_out` and `_in_out` forms are built from the `_in` form by the same mirroring the other families use, so they equal Penner's formulas; `Interps()` lists them after `cubic` and `expo` respectively, which fixes the cutscene easing enum order that `TestClipEasingSchemaEnumListsAcceptedNames` pins.
- `Curve` and numeric `Track` take `extrapolateBefore` and `extrapolateAfter`; a side's own field wins over `extrapolate`, which stays the both-sides shorthand, so existing files keep their meaning. `cyclesBefore` / `cyclesAfter` limit a cycling side (`cycle`, `cycleOffset`, `pingPong`) to that many repetitions outside the keyed range, Blender's Cycles-modifier count, and hold where the last one ends (the start of the earliest one before the keys); 0 repeats forever. A count on a non-cycling side, a negative count, or any of these fields on a frame or color track is refused at load. `Curve.Extrapolation()` / `Track.Extrapolation()` report the effective mode per side; `animclip` uses it to decide which tracks playback and root motion re-evaluate outside the timeline, and the editor's F-curve view uses it to sample each side's tail densely only when that side cycles.
- `Curve.Noise` reuses `TrackNoise` and its validation, sampled at the evaluated time and added after extrapolation, exactly as on a track.
- `labelStyle` adds `lineHeight` (a multiple of the font's line height, 0 = the font's) and `letterSpacing` (pixels at `size`, any finite sign). The text layer gets `PlatformStyle.LineHeightScale` and `PlatformStyle.LetterSpacing`; `gameui.Label` and `TextDrawParams` get `LineHeightScale` and `LetterSpacing`, scaled by `TextScale` and by `FitToBox` like the font size.

## Letter spacing contract

- Platform text cannot add tracking inside one `FillText`, so a spaced line is drawn as one segment per spaced unit at explicit x positions, in visual order from `l10n.BidiLevels` / `ReorderLevels`, each unit wrapped in a direction mark when the run is not plain left-to-right (the same technique as the existing CJK justification path).
- A spaced unit is a grapheme cluster, except that adjacent letters of a cursive script (Arabic, Syriac, N'Ko, Mongolian and the other joining scripts) stay in one unit, as CSS Text 3 recommends, so a word keeps its joins. Gaps touching a tab are not widened; the tab still advances to its stop.
- The measured width of a spaced run is the sum of its units' widths plus the gaps, so measurement and drawing agree exactly. `LetterSpacingGaps(line)` exposes the gap count so a custom `TextMeasurer` / `TextDrawer` pair (bitmap fonts) can match the widget's layout.
- With `LineHeightScale` and `BaselineTop`, half of the added height goes above each line, so `gameui`'s middle-baseline labels, which `drawText` turns into a top-baseline draw at `y - height/2`, keep the text centered in the taller line box.

## Alternatives considered

- **One `cycles` count for both sides**: the issue text reads that way and it is one field fewer, but Blender's modifier, the main source being matched, counts each side separately, and a single count cannot say "repeat after, hold before after one".
- **Refusing `extrapolate` together with a per-side field**: stricter, but it would force a writer that sets one side to restate the other; "side wins" keeps `extrapolate` meaningful as a default and every combination still round-trips.
- **Letter spacing in ems**: consistent with `Options.LineSpacing` on bitmap text, but the issue and every engine's label style specify tracking in pixels at the style's size, and pixel fonts need whole-pixel tracking.
- **Splitting cursive words per cluster like every other script**: simpler and what the CJK justification path already does, but it visibly breaks Arabic joining, and the issue's motivating use (labels) commonly carries localized text.
- **Letter spacing on bitmap and SDF `Options`**: useful for pixel fonts drawn from atlases, but `LabelStyle` applies only to `gameui.Label` and `PlatformStyle`; bitmap renderers receive the value through `TextDrawParams` and can apply it in their own drawer.

## Consequences

- Kiln and similar exporters can write these curves and label styles exactly instead of baking them.
- A spaced platform line issues one `FillText` per unit instead of one per line, and measurement measures each unit; unspaced text keeps the single-call path, so existing labels cost nothing extra.
- Kerning and ligatures across spaced units are lost, which is the expected look of tracked text; cursive scripts keep both inside a word.
- Explicit bidi embedding controls inside a cursive word can give the merged unit two levels; it is ordered by its first character's level and the platform shapes the rest inside the unit.

## Verification

- `go tool nsgo test ./pkg/resource/... ./pkg/text ./pkg/gameui/gamewidget ./pkg/animclip ./pkg/cutscene ./pkg/tween`: `TestQuartQuintCircMatchPenner` and `TestCurveQuartQuintCircKeysEvaluatePenner` compare against Penner's closed forms; `TestCurveExtrapolatesEachSideSeparately`, `TestCurveCycleCountStopsRepetition` and `TestTrackExtrapolatesEachSideSeparately` cover per-side modes and limits; `TestPlayerExtrapolatesEachSideWithCycleLimit` checks `animclip` against `Animation.Sample` and `TestRootMotionExtrapolatesOneSide` checks root motion on a track that extrapolates one side only; `TestCurveNoiseIsDeterministicPerSeed` checks seed determinism, equality with a track's noise, round-trip and `Clone`; `TestLabelStyleLineHeightAndLetterSpacingLayOutText` checks the issue's 2 px per gap and 1.5x line pitch on a `gameui.Label` and through `PlatformStyle`; the `pkg/text` letter-spacing tests cover gaps, alignment, tabs, Arabic, justification, vertical text and `FitToBox`.
- `go run ./tools/gameschema -check` after regenerating `resource.v1.json`, `cutscene.v2.json` and `schemadocs/docs.json`.

Builds on [animation extrapolation](2026-12-05-animation-extrapolation.md) and [text effects and labelStyle](2026-12-01-text-effects-and-label-style.md).
