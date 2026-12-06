# Agent Note: Per-paragraph auto direction and logical start/end alignment

Status: implemented

## Problem

After [Grapheme-safe rich text and RTL ordering](2026-11-29-rich-text-graphemes-rtl.md), [Rich platform text shaped by runs](2026-12-03-rich-platform-shaped-runs-1420.md), and [Bitmap and SDF fonts join Arabic through presentation forms](2026-12-04-bitmap-arabic-presentation-forms-1420.md), two layout contracts in #1420 remained open:

- `DirectionAuto` detected base direction per wrapped line instead of per paragraph. When an Arabic or Hebrew paragraph wrapped so a continuation line began with a Latin identifier, digits, or punctuation (for example `"مرحبا NSGo!"` wrapping before `"NSGo!"`), the continuation line fell back to LTR, moving trailing punctuation to the wrong side and breaking alignment.
- `text.Align` only offered physical `AlignLeft`, `AlignCenter`, and `AlignRight`, so callers could not ask a dialogue box or label to follow the paragraph's base direction (`start`/`end`) without manually resolving direction per paragraph.
- In addition, `visualOrderLine` (`pkg/text/linebreak.go`) and the fast path in `Font.layoutIntoCache` (`pkg/text/draw.go`) returned early for `DirectionLTR` without checking `isPureASCII`, so embedded RTL runs inside an explicit `DirectionLTR` bitmap or SDF line were never reordered visually.

## Decision

- `LayoutLines` (`pkg/text/linebreak.go`) computes each paragraph's UAX #9 P2/P3 base direction once (`l10n.TextDirection(para)`) before wrapping and carries it alongside each output line in `LineLayout.lineDirs` (sliced with `Lines` when `MaxLines` truncates). `layoutRichLines` (`pkg/text/rich.go`) does the same via `wrappedRichLine{tokens, autoDir}`, computing `l10n.TextDirection(string(richRunes(para)))` per paragraph so inline icons count as neutral `U+FFFC` and overrun/ellipsized continuation lines still inherit their paragraph's direction.
- `resolveBaseDirection(dir, autoDir)` resolves explicit `DirectionLTR`/`DirectionRTL` overrides or falls back to the paragraph's `autoDir`, and passes the resolved `l10n.Direction` directly into `visualOrderLineDir`, `Font.visualLineDir`, `reorderRichLine`, and `shapePlatformLine`.
- `text.Align` adds `AlignStart` and `AlignEnd` after `AlignRight` (keeping `AlignLeft == 0` unchanged for backwards compatibility). `resolveAlign(align, baseDir)` maps `AlignStart` to `AlignRight` in RTL and `AlignLeft` in LTR, and `AlignEnd` to the opposite edge, across `Font.Layout`, `Font.Draw` (reusing `bitmapDrawCache.lineDirs` so the ASCII fast path remains zero-allocation), `SDFFont.Layout`/`Draw`/`LayoutWorld`/`AppendWorldQuads`, `DrawPlatform` (updating `SetTextAlign` only when a paragraph switches direction, preserving exact single-direction `DrawOp` sequences), `LayoutRich`, and `LayoutRichPlatform`.
- `visualOrderLineDir` and `Font.layoutIntoCache`'s fast path skip bidi only when `base == l10n.DirLTR && isPureASCII(line)` (or `opts.Direction != DirectionRTL && isPureASCII(s)`), so explicit `DirectionLTR` still reorders embedded RTL words in bitmap and SDF fonts, matching rich text.

## Alternatives considered

- **Re-detect direction from the full input string instead of per paragraph**: simple to pass one `l10n.Direction` everywhere. Rejected because a multi-paragraph text block mixing an RTL paragraph and an LTR paragraph (such as a localized title followed by an English note, or vice versa) must resolve each paragraph independently under UAX #9 rule P1/P2/P3.
- **Make `AlignStart` the zero value of `text.Align`**: matches CSS logical defaults. Rejected because changing `AlignLeft`'s zero value is a breaking change for every existing caller that relies on zero-initialized `Options`, `PlatformStyle`, `SDFOptions`, and `RichOptions` staying physically left-aligned.
- **Expose `ParagraphDirs []l10n.Direction` on `LineLayout`**: lets external callers read paragraph directions from `LayoutLines`. Rejected for now because `LineLayout` is a line-breaking result and no external caller needs per-line directions from it; keeping `lineDirs` unexported avoids widening the public API unnecessarily.

## Consequences

- Multi-line RTL paragraphs keep consistent RTL base direction, punctuation placement, overrun ellipsis side, and `AlignStart`/`AlignEnd` alignment on every wrapped continuation line across bitmap, SDF, world, platform, and rich text layouts.
- Mixed-direction multi-paragraph blocks under `DirectionAuto` + `AlignStart`/`AlignEnd` align each paragraph to its own reading-direction edge, including `DrawPlatform` outlines and underline/strikethrough decorations.
- `Font.Layout` and `Font.Draw` under explicit `DirectionLTR` now incur `l10n.VisualOrder` for non-ASCII lines so embedded RTL text renders in visual order; pure-ASCII lines still hit the zero-allocation fast path.
- Remaining in #1420: GUI before/after screenshots of Arabic and Hindi dialogue boxes, which require an interactive GUI render rather than headless tests.
