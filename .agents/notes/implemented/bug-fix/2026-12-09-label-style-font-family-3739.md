# Agent Note: a label style's font is a family name, and game check warns about a path

Status: implemented

## Problem

`resource.LabelStyle.Font` (`pkg/resource/label_style.go`) was documented as "a font family name or project-relative font asset path", but `ApplyLabel` and `PlatformStyle` only copy it into `core.Font.Family`; nothing loads it as a file, and `game check` neither checked `*.labelstyle.yaml` files nor treated the value as a reference ([#3730](2026-12-09-sdf-font-page-refs-3730.md) found this). An author who wrote a path got the default font with no error (issue #3739).

## Decision

- The code's behaviour is the contract: `Font` is a font family name. The comment says so, names where a family comes from (a system font, or a font file the app registers with `nsgo.Fonts` or `Scope.RegisterFont`), and says a path draws the default font and that `game check` warns about one. `docs/en|zh/resources.md` and the published `resource.v1.json` say the same.
- `assetcheck` checks every `*.labelstyle.yaml` / `*.labelstyle.yml` file (`checkLabelStyleFile`): a file that does not parse as a `LabelStyle` is a problem at the line its `loaderr.Error` gives, and a `font` that holds `/` or `\`, or ends in a font file extension (`.ttf`, `.otf`, `.ttc`, `.otc`, `.woff`, `.woff2`, `.dfont`, `.fnt`), is a warning at the `font` line.
- `LabelStyle.Validate` does not reject such a value: a family name is free text and the runtime cannot know which families the platform has, so only the authoring check flags the likely mistake.

## Alternatives considered

- **Load a font file named by `Font`**, resolving it like `label3d.font` and tracking it as a reference for `game check` and `game mv` — what the old comment promised. But a label style feeds platform text (`gamewidget.Label`, `text.PlatformStyle`), which finds fonts by family through the platform; NSGo makes a file's families available app-wide with `nsgo.Fonts` at start or `Scope.RegisterFont`, which needs a `Scope` and is not per style. `ApplyLabel` and `PlatformStyle` are pure functions with no file access or scope, so loading would mean reading the file's name table to find its family, registering it from a place that has a scope, and waiting for the platform to pick it up, all duplicating what `nsgo.Fonts` already does. `label3d.font` is different: `scenemodel` rasterizes that font itself. Themes (`resource.Theme` font `family`) are family names too, so styles and themes stay alike.
- **Reject a path-looking value in `Validate`** — it would turn a silent fallback into a load error at run time, but would also break loading of existing files and could reject an unusual real family name; the issue asks for a `game check` report.

## Consequences

- **Benefits**: the documented meaning matches the code; a path in a label style shows up as a `game check` warning at its line, and a broken label style file is reported even when no scene field names it.
- **Costs and known limits**: the path test is a heuristic: a family name containing `/` would be warned about, and a path without a separator or font extension is not. `game check` does not verify that the family exists, which it cannot know without the target platform. Label style files that never loaded before now fail `game check`.

## Verification

`TestCheckLabelStyleFonts` (`pkg/tooling/assetcheck/label_style_test.go`) checks a family name (`Inter`, `Menlo`) gets no warning; `fonts/Inter-Bold.ttf`, `Inter.OTF` and `fonts\Inter.woff2` each get one at line 4 naming the value; and a file with `weight: heavy` is a problem at line 3. It fails on main, where label style files are not checked.
