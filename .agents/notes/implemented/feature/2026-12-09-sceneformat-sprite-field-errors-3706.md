# Agent Note: sprite frame and atlas failures carry a FieldError at sprite.frame and sprite.atlas

Status: implemented

## Problem

Since #3700 a 2D object that fails in `Build`, `Instantiate` or `NewInstancePool` returns a `*sceneformat.ObjectError`, but the two most common sprite failures named the field only in their text: a frame the atlas lacks (`atlas %q has no frame %q`, `pkg/sceneformat/build.go` and twice in `instance.go`) and an atlas that does not load (`sceneformat: resolve atlas %q: %w`). A tool that points at `sprite.frame` or `sprite.atlas` on the object's line had to match these messages, and a caller could not tell a missing frame from other failures without them.

Issue #3706 described the atlas failure as returned with no object. That was true before #3701; on current main the sprite site already wraps the getter's error in the `ObjectError` of the object being built, which, because a failed load is not cached, is the first object in build order that names the atlas.

## Decision

- `ErrMissingFrame` is exported from `pkg/sceneformat/object_error.go`. The missing frame is an unexported `*missingFrameError` whose `Error()` writes `atlas %q has no frame %q` and whose `Is` matches `ErrMissingFrame`, so the message keeps its bytes.
- The object builders (`buildObject`, `buildSubtreeObject` and the pool's `compileNode`) do not know the object's place in the document, so the sprite sites return `objectFieldErr(layer, id, err, "sprite", "frame")` or `"sprite", "atlas"`: an `ObjectError` around an unexported `objectFieldError` holding the steps below the object. The entry point that knows the document replaces it with `&FieldError{Path: <object path> + steps, Err: err}` (`locateObjectField`), as `scenemodel.locateBuildError` does for 3D objects:
  - `Build` finds the object by ID in its layer of the document as it stood before data layers dropped unloaded objects (after `Resolve`, for a scene that instances or inherits others), so the indices count the objects the scene lists.
  - `Instantiate` strips the instance prefix from the ID and finds the object in the instanced document (resolved, when it refers to other scenes).
  - `NewInstancePool` finds the object in the layer of the pooled document it was compiling.
  - An object a data layer loads after `Build` is located through its blueprint's document path, ([#3721](2026-12-09-sceneformat-atlas-field-errors-3721.md)), and an object the streamer loads from a cell through the cell fragment, inside a `*CellError` naming the fragment ([#3727](2026-12-09-sceneformat-source-field-errors-3727.md)).
- `FieldError.Error()` is `Err`'s message, so `ObjectError`'s message is unchanged, and the atlas `FieldError` wraps the getter's error, which still wraps the resolver's.

## Alternatives considered

- **Thread the object's document path through the builders** — every recursive call and the instance root, whose children concatenate the instanced document's layers, would carry a path, and data-layer filtering in `Build` would still shift the indices; looking the object up by ID on the error path costs nothing when nothing fails.
- **Resolve every atlas in a pass before building objects, keyed to the first object naming it** — reorders resolver calls for every scene to serve the error path, and a tilemap or particle atlas could then fail at a sprite that did not cause the load.
- **Wrap the frame error with `fmt.Errorf("%w ...", ErrMissingFrame)`** — the sentinel's text would enter the message.

## Consequences

- **Benefits**: tools locate a missing frame or an unloadable atlas at the object's `sprite.frame` or `sprite.atlas` with `errors.As`, and test for a missing frame with `errors.Is(err, sceneformat.ErrMissingFrame)`; messages are unchanged.
- **Costs and known limits**: the path is into the document the call built, which for a scene that instances or inherits other files is the resolved document, as for `scenemodel`. An atlas failing first at a particle, tilemap or skeletal component is reported there, with that field's `FieldError` ([#3721](2026-12-09-sceneformat-atlas-field-errors-3721.md), [#3727](2026-12-09-sceneformat-source-field-errors-3727.md)).

## Verification

`TestSpriteFieldErrors` in `pkg/sceneformat/object_error_test.go` covers a missing frame and an unloadable atlas in `Build` (a child in the second layer, after an object a data layer leaves unloaded), `Instantiate` (a child in the instanced document's second layer, with a prefix) and `NewInstancePool`, checking the `ObjectError`'s layer and object, the `FieldError`'s path and message, the full message and `errors.Is(err, ErrMissingFrame)`. `TestSpriteAtlasLoadKeepsCause` checks that the first of two objects naming a failing atlas gets the `FieldError`, that `errors.Is` reaches the resolver's `fs.ErrNotExist`, and the exact message. `TestObjectErrors` from #3700 passes unchanged.
