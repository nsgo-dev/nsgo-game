# Agent Note: track the page images of a label3d SDF font

Status: implemented

## Problem

A `label3d.font` may name a `.json` (msdf-atlas-gen) or `.fnt` (BMFont with a `distanceField` record) signed-distance-field font. `loadLabelFont` in `pkg/scenemodel/billboards3d.go` loads it with `text.LoadSDFFont` and reads each page image through the `ImageResolver`, relative to the font's folder: a BMFont page's `file`, or, when the file is empty or the font is msdf-atlas-gen JSON (which names no page), the font's base name with `.png`. `pkg/tooling/refs` recorded `label3d.font` (#3720) but never read the font file (nsgo-dev/nsgo-game#3730), so a missing page passed `game check` and failed only at Build, moving the font alone to another folder broke every page path, and moving or renaming a page broke the font.

## Decision

- `pkg/tooling/refs/sdffont.go`: after the scene pass, `readSDFFonts` reads each existing `.fnt` or `.json` a `FieldLabel3DFont` reference names, and that Scan has not read as something else, as `KindSDFFont`, in the form `text.LoadSDFFont` would choose from its first byte: BMFont JSON (`pages`), msdf-atlas-gen JSON (`atlas`, no `pages`), BMFont XML (`<page file=...>`, through `encoding/xml` with the attribute's span found in the raw start tag), or BMFont text (`page ... file=...`, quoted or bare, as `parseKeyValues` reads it).
- Each written page is a `FieldFontPage` reference relative to the font (`FromFile`) with the span of its value, so `game mv` rewrites it in place when the font or the page moves. Two new `syntax` values write the new value back: `syntaxBMFont` in double quotes without escapes, and `syntaxXML` in double quotes with `html.EscapeString`.
- An implied page (msdf-atlas-gen, or an empty `file`) is a reference with the unexported `implied` flag, held at the font file with line 0. `planner.rewrite` accepts a move only when the page ends up at `impliedFontPage` of the font's new path, which a folder move gives, and refuses any other move with a message saying the two must move together. `game index` skips implied references when it points references at moved files, and `MovedHint` gives no hint for them, since no file holds a path to update.
- Only fonts a `label3d.font` names are read, so the `.fnt` outputs of game.yaml font targets and unrelated `.json` files are left alone.
- `game check` needs no code of its own: `checkRefs` reports every missing reference at its file and line.
- `docs/en/scenemodel.md` and `docs/zh/scenemodel.md` describe this under "Checking and moving"; `pkg/tooling/refs/doc.go` lists the new file kind.

## Alternatives considered

- **Report an implied page at each `label3d.font` line**: the issue's acceptance suggests this, but the page belongs to the font, so a font that several scenes name would give the same problem once per label. It is reported once, against the font file.
- **Move an implied page along with its font in `game mv`**: convenient, but `game mv` moves exactly what it is asked to and refuses anything that would break a reference, so a refusal matches the rest of the tool.
- **Track `label_style.font` in `pkg/resource` as well**: its doc comment said it may be a project-relative font path (corrected in [#3739](2026-12-09-label-style-font-family-3739.md)), but `ApplyLabel` and `PlatformStyle` only copy it into `core.Font.Family`, a family name the platform resolves among registered fonts, and nothing loads it as a file, so it is not a file reference.

## Consequences

- **Benefits**: a missing SDF font page fails `game check`, and moving a BMFont SDF font or its pages keeps the font working.
- **Costs and known limits**: `game check` checks that pages exist, not that the font parses or the pages decode. A font only a scene-shaped prefab or another file kind names is read only when the label3d reference that names it is scanned. Rewriting a BMFont text value always writes it quoted.

## Verification

`pkg/tooling/refs/sdffont_test.go`: `TestSDFFontPagesScanned` checks the page references and lines of a text, an XML (with an escaped `&amp;`), a BMFont JSON and an msdf-atlas-gen font, and that an unrelated `.json` with `pages` is not read. `TestSDFFontPagesMissing` checks the four missing-page problems. `TestSDFFontPagesMove` moves the text and XML fonts and a JSON font's page and compares the rewritten fonts byte for byte, requires refusals for moving or renaming the msdf font or its page alone, and moves their folder cleanly. `TestSDFFontPagesChecked` (`pkg/tooling/assetcheck/sdffont_test.go`) runs `assetcheck.Check` with and without the pages. All four fail with `readSDFFonts` disabled.
