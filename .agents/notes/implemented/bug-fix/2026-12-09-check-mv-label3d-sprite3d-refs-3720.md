# Agent Note: game check and game mv follow label3d.font and sprite3d.texture

Status: implemented

## Problem

#3710 (for #3703) made `scenemodel.Build` load the file an object's `label3d.font` names (`.ttf`, `.otf`, or a `.json` / `.fnt` signed-distance-field font) and the image its `sprite3d.texture` names, but `pkg/tooling/refs`, which enumerates every file reference for `game check`, `game mv`, `game index` and the editor's `MoveFile`, never learned either field (nsgo-dev/nsgo-game#3720). A missing or misspelt font or texture passed `game check` and only failed at `Build`, and moving the file with `game mv` silently left every scene naming it broken. The issue also names the CSG `text` shape's `font`; that one was already a reference since #3207 (`FieldCSGFont`, scanned beside the other object fields, with its own load and glyph check in `pkg/tooling/assetcheck/scene.go`), so only the two #3710 fields were missing.

## Decision

- `pkg/tooling/refs/scan.go` adds `FieldLabel3DFont` ("label3d font") and `FieldSprite3DTexture` ("sprite3d texture") and records `label3d.font` and `sprite3d.texture` everywhere `csg.font` is recorded: a prefab document, a scene's `overrides`, an object, and an object's `overrides`, children included through `objectRefs`' recursion.
- `game check` needs no code of its own: `checkRefs` in `pkg/tooling/assetcheck/assetcheck.go` reports every scanned reference whose target is missing at its file and line, and `game mv` rewrites every scanned reference, keeping the rest of the file byte for byte.
- `sprite3d.texture` came in the same #3710 with the same gap, so it is fixed here too rather than left for a separate issue.
- `docs/en/scenemodel.md` and `docs/zh/scenemodel.md` list both fields under "Checking and moving"; `pkg/tooling/refs/doc.go` lists them with the other scene references.

## Alternatives considered

- **A dedicated label3d check in assetcheck that also loads the font**: would catch a font that is present but does not parse, as the CSG text check does, but loading `.json` / `.fnt` SDF fonts with their pages needs `scenemodel`'s loader and an image resolver; the missing-file check is what the issue asks for, and a load check can follow on its own.

## Consequences

- **Benefits**: a missing label font or sprite sheet fails `game check` at its line, and moving either keeps scenes, overrides and prefabs working.
- **Costs and known limits**: `game check` does not parse the font or decode the texture, so a present but broken file still fails only at `Build`. The page images a `.json` or `.fnt` SDF font reads from its own directory are not references, so moving such a font alone with `game mv` leaves its pages behind; move the folder instead.

## Verification

`TestSceneBillboardRefsScanAndMove` (`pkg/tooling/refs/billboards3d_test.go`) scans both fields in an object, a child, an object's override, a scene's override and a prefab, checks each reference's line, moves the font and the texture with `PlanMove` and requires every site rewritten and the project clean. `TestSceneBillboardRefsMissing` requires `Check` to report each missing one at its line. Both fail before this change. `TestBillboard3DRefs` (`pkg/tooling/assetcheck/billboards3d_test.go`) runs `assetcheck.Check`, the `game check` core, on a scene with both fields: clean with the files present, and a problem at each field's line once they are removed.
