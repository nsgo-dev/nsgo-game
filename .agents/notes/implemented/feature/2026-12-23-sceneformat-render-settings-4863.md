# Agent Note: Scene render settings (`SceneDoc.Render`)

Status: implemented

## Problem

Scene YAML files carried 2D/3D cameras and environment settings, but had no place to store DCC-authored render output settings (output resolution, pixel aspect ratio, frame rate, and frame range). Importers such as Kiln's `.blend` pipeline had to report Blender's render size, pixel aspect, and fps out of band in JSON summaries rather than preserving them in the scene document, and headless renderers (`scenemodel.RenderImage`, `scenemodel.NewImageRenderer`, and `game render`) always fell back to hardcoded 1280x720 square-pixel defaults.

## Decision

Add an optional top-level `Render *RenderDoc` (`yaml:"render,omitempty"`) field to `sceneformat.SceneDoc` across all scene format versions:

- `Resolution *[2]int` (`yaml:"resolution,omitempty,flow"`): positive `[width, height]` pixel dimensions.
- `PixelAspect *float32` (`yaml:"pixelAspect,omitempty"`): finite positive pixel width-to-height ratio, defaulting to `1` when nil.
- `FPS *float32` (`yaml:"fps,omitempty"`): finite positive nominal frame rate.
- `FrameRange *[2]int` (`yaml:"frameRange,omitempty,flow"`): optional inclusive `[start, end]` frame range with `start <= end`.

Helper methods on `*RenderDoc` (`EffectiveResolution`, `EffectivePixelAspect`, `EffectiveAspect`) provide nil-safe defaults so callers compute the display aspect ratio consistently as `float32(width) * pixelAspect / float32(height)`.

`Clone`, `Resolve` (child `Render` replaces base `Render` when set, otherwise inherits base's), `PartitionScene`, three-way `Merge` (field-by-field merge on `render.*` plus delete/modify conflict detection), and `ApplyConflictField` (`sceneConflictRoots["render"]`) all handle `RenderDoc`.

In `scenemodel`, `Built` retains a cloned `Render *sceneformat.RenderDoc`, `RenderImageOptions` adds an optional `PixelAspect float32` override (0 defaults to `built.Render.EffectivePixelAspect()`), and `RenderImage` / `NewImageRenderer` default omitted `Width`/`Height` to `render.EffectiveResolution(1280, 720)` and compute camera aspect via `float32(Width) * PixelAspect / float32(Height)`. In `internal/gamecli`, `game render` checks whether `-size` was explicitly passed on the command line: when omitted, it defaults to `resolved.Render.EffectiveResolution(1280, 720)`, and both raster, pathtrace, and timeline paths use `resolved.Render.EffectiveAspect(width, height)`.

## Alternatives considered

- **Separate `width`/`height` scalar fields instead of `resolution: [w, h]`**: Simpler individual overrides, but inconsistent with issue #4863's proposed `resolution: [w, h]` syntax and with existing fixed-tuple conventions in `sceneformat` (`LightProbeGridDoc.Counts *[3]int`, `Sprite3DDoc.Range *[2]int`). Using `*[2]int` with `flow` keeps YAML compact, refuses partial/oversized tuples on parse/validate, and reflects cleanly into JSON Schema.
- **Restricting `render` to scene format version 4 only**: Rejected because output resolution, pixel aspect, fps, and frame range are dimension-agnostic scene metadata (like `virtualWidth`, `navMesh`, and `lighting2d`), not 3D-only features.
- **Putting `pixelAspect` on `Camera3DDoc` instead of `SceneDoc.Render`**: Rejected because pixel aspect ratio is a scene/output-format property in DCCs (such as Blender's render output settings) shared across cameras in the scene.

## Consequences

- **Benefits**: DCC importers can round-trip output resolution, anamorphic pixel aspect, fps, and frame range losslessly inside `.scene.yaml`; headless `scenemodel` and `game render` calls honor authored resolution and pixel aspect automatically while preserving explicit caller/CLI overrides; all published scene JSON Schemas (`scene.v1.json`–`scene.v4.json`) and embedded `schemadocs` document and validate `render`.
- **Costs**: `SceneDoc` gains one top-level optional field, requiring updates to `TestMergeCoversAllDocumentFields`, `Clone`, `Resolve`, `PartitionScene`, `Merge`, `ApplyConflictField`, and regenerated JSON schemas. Existing callers that omit `Width`/`Height` on a scene that now declares `render.resolution` will render at the scene's resolution instead of 1280x720 (the intended behavior).
