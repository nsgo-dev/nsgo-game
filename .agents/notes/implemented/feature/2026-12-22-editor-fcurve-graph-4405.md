# Agent Note: Interactive Animation and Cutscene F-Curve Graph Editor with Bézier Tangent Handles

Status: implemented

## Problem

`pkg/resource/curve.go` defines `InterpBezier` with cubic Bézier tangent handles (`Key.In` and `Key.Out` as `*[2]float32`) and `pkg/animclip/player.go` evaluates them at runtime via `resource.EvalBezierSegment`. However, `pkg/editor` previously rendered only 1D horizontal dope-sheet lanes (`pkg/editor/animation_ui.go`) with no 2D Time-vs-Value F-Curve graph canvas and no command API to inspect, constrain, or drag tangent handles. Selecting `InterpBezier` in the editor left `Key.In` and `Key.Out` nil, silently falling back to linear chord interpolation (nsgo-dev/nsgo-game#4405).

## Decision

Add an undoable F-Curve and Bézier handle command layer in `pkg/editor/animation_fcurve.go` and a shared 2D interactive F-Curve graph view in `pkg/editor/fcurve_ui.go`, integrated into both `pkg/editor/animation_ui.go` and `pkg/editor/cutscene_ui.go`:

- **Automatic smooth Bézier initialization**: Switching a numeric key to `resource.InterpBezier` via `Editor.SetKeyInterp` initializes smooth clamped Catmull-Rom-like `In`/`Out` handles (using 1/3 adjacent segment duration, zero slope on endpoints and local extrema to avoid overshoot) on that key and on the next key's `In` handle when unset, and records `FCurveHandleAuto` mode. Non-Bézier keys with nil handles are never mutated, preserving byte-identical YAML for existing linear/smooth/step clips.
- **Handle modes in editor state (not in `resource.Key` YAML)**: Per-key `FCurveHandleMode` (`Auto`, `Aligned`, `Broken`, `Flat`, `Free`) is stored in `fcurveEditorState.modes` (snapshotted/restored inside `clipCmd` on undo/redo) and inferred geometrically from `In`/`Out` when opening clips from disk, keeping the `resource.Animation` YAML schema unchanged.
- **Strict validation and monotonic time clamping**: `SetKeyHandles` rejects non-finite (`NaN`/`Inf`), wrong-sign (`In[0] > 0`, `Out[0] < 0`), or past-neighbor offsets. Interactive handle drags (`BeginFCurveHandleDrag`/`UpdateFCurveHandleDrag`/`EndFCurveHandleDrag`) reject `NaN`/`Inf`, clamp `In[0]` to `[-dtPrev, 0]` and `Out[0]` to `[0, dtNext]` in `float32`-safe precision matching `resource.Animation.Validate`, enforce mode constraints (`Aligned` preserves collinear opposite direction even when clamped to a neighbor bound; `Flat` forces `dv = 0`; `Broken`/`Free` leave the opposite handle untouched), and promote manually dragged `Auto` handles to `Aligned`.
- **Coalesced drag lifecycle and cancellation**: Both handle drags and single/multi-key drags (`BeginFCurveKeyDrag`/`UpdateFCurveKeyDrag`/`EndFCurveKeyDrag`) compute live updates from pre-drag snapshots, skip pushing any undo entry when the final clip equals the pre-drag snapshot (zero-delta early-out), and commit one `clipCmd` on change. `CancelFCurveDrag` runs before `editClip`, `swapClipWithSaved`, `Undo`, `Redo`, `Play`, and tab switches so stale drag state can never overwrite programmatic edits.
- **Cutscene F-Curve integration via live overlay FS**: Cutscene `TrackAnimation` clips reference `resource.Animation` files on disk. `OpenCutsceneClipFCurve` loads the referenced animation into the F-Curve editor, maps playhead scrubbing between cutscene time and clip local time (`CutsceneClipLocalTime`/`SeekCutsceneFromClipTime`), and `cutsceneProjectFS` wraps disk reads with `cutsceneClipOverlayFS` so the cutscene preview stage updates live while dragging Bézier handles before saving.
- **Theme-reactive canvas and UI**: `fcurve_ui.go` reads all colors dynamically from `Editor.Palette(cx)` (mapping XYZ properties to `AxisX`/`AxisY`/`AxisZ` and other tracks to semantic palette tokens), satisfying `TestSpecNoHardcodedColorLiteralsInEditor` and `TestSpecNoDarkOnlyPackageColorVarsInEditor` across live Light/Dark switches.

## Alternatives considered

- **Persisting `handleMode` in `resource.Key` YAML**: Would preserve whether a handle was `Auto` vs `Aligned` or `Broken` vs `Free` across editor restarts, but requires a cross-package schema and JSON Schema change in `pkg/resource` (outside this PR's `pkg/editor`-only isolation boundary) and adds authoring-only metadata to runtime animation files. Keeping handle mode in editor state with geometric inference on load keeps the runtime format minimal and matches existing `Key.In`/`Key.Out` contracts.
- **Separate F-Curve implementation for Cutscene tracks**: Cutscenes animate numeric curves through `TrackAnimation` clips referencing `resource.Animation` assets rather than an independent curve type. Sharing `fcurveGraphView` and the `Editor` F-Curve command API avoids duplicated drag/constraint logic and ensures identical undo/redo and YAML persistence behavior.

## Consequences

- **Benefits**: Authors can visually inspect and shape cubic Bézier animation and cutscene curves with live viewport preview, single-step undo/redo, multi-key box selection, and deterministic YAML round-trips that drive `animclip` playback identically.
- **Costs and known limits**: Handle mode distinction between `Broken` and `Free` (or `Auto` vs manually collinear `Aligned`) is session-scoped and inferred geometrically when reopening a saved `.animation.yaml` file. Color and discrete sprite-frame tracks remain dope-sheet-only and are omitted from the 2D numeric F-Curve canvas.

## Verification

`pkg/editor/animation_fcurve_test.go` (`TestFCurveSwitchToBezierInitializesAutoTangentsAndNonLinearEval`, `TestFCurveHandleModesValidationAndUndo`, `TestFCurveMultiKeyBoxSelectDragAndCancellation`, `TestFCurveViewportZoomPanFitRoundTrip`, `TestFCurveYAMLRoundTripAndRuntimePlayback`, `TestFCurveUIViewToggleAndThemeSwitch`, `TestFCurveCutsceneTrackIntegration`), plus `TestLocaleCatalogsComplete`, `TestSpecNoHardcodedColorLiteralsInEditor`, `TestSpecNoDarkOnlyPackageColorVarsInEditor`, `go tool nsgo check ./pkg/editor/...`, `GOOS=js GOARCH=wasm go build ./pkg/editor/...`, `staticcheck`, and `internal/repocheck`.
