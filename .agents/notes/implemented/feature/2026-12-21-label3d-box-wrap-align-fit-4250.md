# Agent Note: label3d wraps, aligns and shrinks text to a box

Status: implemented

## Problem

A scene `label3d` had only `text`, `font`, `size`, `billboard` and `outline`, and `scenemodel` laid it out centered on its node with no width limit, so lines broke only at `\n`, could not be aligned, and a runtime string longer than the one the author sized it for (a translation, a shop price) ran off its sign (issue #4250). This extends [scenemodel draws label3d and sprite3d objects](2026-12-09-scenemodel-label3d-sprite3d-3703.md).

## Decision

`sceneformat.Label3DDoc` gains five optional fields, all omitted when zero so existing files save unchanged (`pkg/sceneformat/format.go`), and `scenemodel.Label3D.Value` maps them onto `text.SDFOptions`, which already wraps, aligns and fits world-space text (`pkg/scenemodel/billboards3d.go`):

- `width` (world units, times the node's world X scale) becomes `MaxWidth`: lines wrap at word boundaries within a box of that width centered on the node, as `text.WorldText` centers a `MaxWidth` box on its anchor at `AnchorX: 0.5`. 0 keeps today's unbounded lines.
- `align` is `left`, `center` or `right`; empty is `center`, today's alignment. Without a `width` it aligns lines within the widest one.
- `fit: shrink` sets `FitToBox` with `height` (world units, times the node's world Y scale) as `MaxHeight`; text that fits stays at `size`, longer text scales down uniformly to `SDFOptions`' default floor of a tenth. Validation requires a positive `width` or `height` with `shrink`, and refuses a `height` without `shrink`, since nothing else reads it.
- `lineSpacing` multiplies the font's line height, as the issue proposes; `Value` converts it to `SDFOptions.LineSpacing`'s extra ems as `(m - 1) * LineHeight / Size`. 0 (omitted) means 1.

Every renderer path (`Renderer`, `RenderImage`, the lightbake camera overlay) reads `Value`, so they all lay out the box the same way.

## Alternatives considered

- **Expose `text.SDFOptions` names directly (`maxWidth`, `fitToBox`, `lineSpacing` in extra ems)** — one-to-one with the runtime, but the issue and Kiln's exporter speak in a sign's width, an alignment keyword and a line-height multiple, and extra ems depend on the font's line height, which an author picking a `.ttf` cannot see.
- **Let `height` without `fit` clip or ellipsize overflowing lines** — `SDFOptions` can cap lines with an `Overrun`, but the issue asks only for shrinking; refusing it now keeps that option open without a format break.
- **Make labels lit or emissive (`unlit: false`, `emissive`)** — the issue lists it as optional. Labels already draw unlit at full brightness; taking part in lighting needs the shaded SDF pipeline and the renderer's light bind group in `prepareBillboards`, and an emissive strength above 1 needs HDR color in the RGBA8 glyph instance, so it is left to its own issue.

## Consequences

- **Benefits**: a sign's text fits its board whatever string a game sets at runtime; labels without the new fields lay out and render byte-identically.
- **Costs and known limits**: the box is always centered on the node (no anchor field), and fit shrinks no further than a tenth of `size`, past which text overflows. `width` and `height` scale with the node's X and Y scale while glyphs scale with Y only, so a non-uniformly scaled node gets a wider box, not wider glyphs. The editor inspector does not yet show the new fields; they are edited in the YAML.

## Verification

`pkg/scenemodel/label3d_box_test.go`: `TestLabel3DWrapsToWidthAndAligns` (a sentence over 2 units breaks into several lines within `width: 1`, flush left, right or centered per `align`), `TestLabel3DWidthFollowsNodeScale`, `TestLabel3DFitShrinksIntoBox` (a long string shrinks uniformly into a 1 x 0.4 box, a short one keeps `size`, `height` alone shrinks unwrapped lines), `TestLabel3DLineSpacingMultipliesLineHeight` and `TestLabel3DDefaultBoxFieldsRenderUnchanged` (explicit defaults render byte for byte as a bare label). `pkg/sceneformat/scene3d_test.go`: `TestLabel3DBoxFields` (decode, ordered round trip, omitted when unset) and `TestLabel3DBoxFieldValidation` (each invalid value fails at its own field).
