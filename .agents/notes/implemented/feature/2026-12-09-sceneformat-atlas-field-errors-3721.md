# Agent Note: particle and tilemap atlas failures and data-layer objects carry a FieldError

Status: implemented

## Problem

Since #3706 a sprite's atlas and frame failures carry a `*FieldError` at `sprite.atlas` and `sprite.frame` (see [the sprite note](2026-12-09-sceneformat-sprite-field-errors-3706.md)). Issue #3721 listed three failures that still named their field only in their text:

- A particle emitter's atlas: `buildObject` (`pkg/sceneformat/build.go`, file and effect emitters) and `buildSubtreeObject` (`instance.go`) wrapped a failed load (`particles atlas: %w`), a missing frame (`particles atlas %q has no frame %q`, from `checkParticleFrames`) and an effect's missing frame (`EffectPlayer.SetAtlas`) in a plain `objectErr`.
- A single-grid tilemap's tileset atlas: `buildTilemapBatch` returned `sceneformat: layer %q tilemap: %w` and `... tileset %q has no frame %q` as plain errors.
- Objects in data layers: an object a data layer leaves loaded or active at `Build` already carried a `FieldError`, because `Build` locates it in the document as it stood before data layers dropped unloaded objects. An object left unloaded is built later from its blueprint by `SetDataLayer` or `ApplyDataLayerStates`, through `stageUnprefixedObject`, which had no document path and dropped the field.

## Decision

- Particle sites use `objectFieldErr(..., "particles", "atlas")` for all three failures, so the entry points (`Build`, `Instantiate`) put the `FieldError` at the object's `particles.atlas`. The missing frame is named in the particles or effect file, but the scene's field is the atlas, and the message names the atlas.
- A tilemap is not an object, so `tilemapBuilder.build` receives the tilemap's document path (`layers.<n>.tilemap`, or `tilemaps.<name>` for a `ref`) and `buildTilemapBatch` returns `&FieldError{Path: path + "tileset"}` for an atlas that does not load and `path + "data", "<row*width+col>"` for a tile ID with no frame. A grid a `TilemapResolver` loads from a source file is not in the document, so its failures are located at the tilemap's `source` since [#3727](2026-12-09-sceneformat-source-field-errors-3727.md).
- Each `dataLayerBlueprint` records its object's document path while `Build` prepares data layers (`prepareLayerDataLayerObjects`, `recordDescendantDataLayerBlueprints`), and `objectPath` looks an ID up in the blueprint's original subtree, counting children as the scene lists them even when some stay unloaded. `stageUnprefixedObject` and `insertUnprefixedObject` take that lookup; the streamer passes one into the cell fragment ([#3727](2026-12-09-sceneformat-source-field-errors-3727.md)).
- Messages are unchanged: `FieldError.Error()` is its `Err`'s message.

## Alternatives considered

- **Point a particle's missing frame at `particles.file` or `particles.effect`** — the frame list lives in that file, but the message names the atlas, and choosing another atlas is as likely a fix; one field per failure keeps the rule simple.
- **Wrap tilemap failures in an `ObjectError`** — a tilemap belongs to a layer, not an object, so there is no object ID to give.
- **Locate a data-layer object by searching the original scene document by ID on failure** — `BuiltScene` would have to keep the pre-filter document for its whole life; the blueprint already holds the subtree, so storing its root path costs one slice per blueprint.

## Consequences

- **Benefits**: `game check`, editors and kiln can place these failures on the offending line with `errors.As`.
- **Costs and known limits**: paths are into the document `Build` was given after `Resolve`, as for sprites. Skeletal components, YAML tileset files, Tiled and LDtk sources and streamed cells carry a `FieldError` since [#3727](2026-12-09-sceneformat-source-field-errors-3727.md).

## Verification

`pkg/sceneformat/object_error_test.go`: `TestParticleAtlasFieldErrors` covers a failed load and a missing frame for a file emitter and an effect in `Build` and for a file emitter in `Instantiate`, checking the `ObjectError`, the `FieldError` path and message, and the full message. `TestTilemapTilesetFieldErrors` covers a failed load and a missing frame for an inline grid and a `ref` grid. `TestDataLayerObjectFieldErrors` covers `SetDataLayer` on an unloaded top-level object whose failing child follows a child that stays unloaded, `SetDataLayer` on an unloaded child of a loaded parent, and `ApplyDataLayerStates`, checking paths, `errors.Is(err, ErrMissingFrame)` and the message. All three fail on main before the change.
