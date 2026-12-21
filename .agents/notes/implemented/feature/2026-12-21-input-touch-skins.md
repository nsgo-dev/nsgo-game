# Agent Note: Touch layouts skin controls with atlas regions, name nodes without drawing, and tolerate unknown icons

Status: implemented

## Problem

Kiln's `kiln touchkit` draws on-screen controls (stick base and knob, d-pad, action and pause buttons, idle and pressed) into a TexturePacker atlas and writes the layout with `input.EncodeTouchLayout`, but the layout had no field to say which region draws a control, and `TouchControls.Draw` always drew the vector pad and emitted the accessibility nodes in the same call (#4161). A game that wanted its own art kept a control-to-region map beside the layout, drew the sprites itself from `Controls()`, and hid the vector drawing by giving `Style` colours zero alpha with non-zero RGB, which only works because `VirtualStyle.resolved` treats a zero colour as "use the default". A button naming an icon the running build had not registered with `RegisterTouchIcon` failed the whole layout, so a layout written for one game could not be opened by a tool or another build.

## Decision

- `TouchControlSpec.Skin` is an optional `*TouchSkin` block (`idle`, `pressed`, `knobIdle`, `knobPressed`, `up`, `down`, `left`, `right`) and `TouchLayout.Atlas` an optional slash-separated path, relative to the layout file, of the atlas JSON. Both are plain fields of the version 1 schema: an older reader refuses them as unknown fields, and every layout without them encodes byte for byte as before, so no version bump is needed.
- `ValidateTouchLayout` requires `idle` in every skin and, for the built-in kinds, accepts only the regions the kind draws (`button`: idle, pressed; `dpad`: idle, pressed and the four directions; `stick`: idle, pressed, knobIdle, knobPressed, with knobIdle required). A plugin kind's skin is not restricted, as its `options` are not. `atlas` must not be absolute, use `\` or clean to `.`; `..` stays allowed so an atlas can sit beside the layout's directory.
- `pkg/input` does not import `pkg/sprite`. The game hands `TouchControls.SetSkinRegions` a `TouchSkinRegions` function returning a `TouchSkinRegion` (image, source rectangle, trim offset and untrimmed size, the same fields as `sprite.Frame`), and the docs show the three-line adapter from a `sprite.Atlas`. `SetSkinRegions` refuses, by `controls[i].skin.<field>`, a region the function does not find, and while it is set `SetLayout` and `Load` refuse such a layout too, so a missing region is reported once at load and never silently at draw time. Regions are looked up on every draw rather than cached, so a game that swaps the image behind its function needs no second call.
- With regions set, `Draw` draws a skinned control's regions stretched over its picture: a button over its circle's square or rectangle, a d-pad over its circle's square with the selected directions' regions on top, a stick's base and knob each over the square of its circle where it currently is (the knob radius is `Style`'s `KnobRadiusRatio`), and a plugin control over its frame, `pressed` while `pressedMask` reports any of its actions. A button's text or icon still draws over its region. Without regions, or when a control's current region is missing, the control draws its vector shape, so a tool that opens a skinned layout without the atlas still shows the controls. Draw order is the pad's (`Sticks`, `Controls`, `Buttons`); `build` adds the layout's controls to `Pad().Controls` first and in order, which is how `drawControls` matches a pad control to its spec.
- `TouchControls.DrawNodes` emits the canvas nodes alone, and `Draw` calls it after drawing; a game drawing its own controls calls only `DrawNodes`.
- An unregistered button icon falls back to the button's `text`, or its `label` when it has none, and `TouchControls.Warnings` returns a `*loaderr.Error` per fallback naming `controls[i].icon`. The warnings are rebuilt by every `build`, so they always describe the current layout.

## Alternatives considered

- **Import `pkg/sprite` and take a `*sprite.Atlas`**: the game would pass the atlas it loaded with no adapter. Rejected: every game that links `input` for its keyboard and controller bindings would link the sprite package's atlas loader, effects and shaders, and `input` would depend on a rendering package for one optional feature.
- **A drawing callback (`func(d, region, frame)`) instead of returning a region**: the game could draw with its own sprite batch and tint. Rejected: the issue asks `Draw` to scale the regions to the control's frame, and with a callback every game would reimplement the trim and stretch arithmetic; the region struct keeps that in one tested place.
- **Resolve regions and fail at draw time**: no up-front check. Rejected: a typo in a region name would show as a vector control with no error; checking in `SetSkinRegions` and `build` reports the field.
- **Only emit a warning for unknown icons through a callback or log**: rejected because `pkg/input` has no logger and a callback set after `NewTouchControls` would miss the first build; a `Warnings` slice is readable at any time.
- **Split the alpha trick by adding a `HideShapes` flag to `TouchControls`**: smaller API. Rejected: a game drawing its own controls would still call `Draw` for its side effect of naming nodes; `DrawNodes` says what it does.

## Consequences

- A Kiln touchkit layout loads and draws its art with one `SetSkinRegions` call; layouts keep working in tools without the atlas, drawn as vectors.
- The alpha trick is no longer needed; `DrawNodes` keeps controls reachable by screen readers and `nsgotest` for games that draw their own.
- A layout naming an unknown icon loads, with the fallback reported instead of a failure; a game that relied on the old error to catch a misspelt icon must now read `Warnings`.
- A skinned stick's knob size still comes from `Style.KnobRadiusRatio`, not from the layout; a skin cannot change the knob's size relative to the base. Region flips (`sprite.Frame.FlipX`/`FlipY`) are not carried by `TouchSkinRegion`, so a flipped atlas frame draws unflipped.
- Related: [on-screen touch controls](2026-11-27-input-touch-controls.md), whose icon refusal this note replaces with the fallback.

## Verification

- `go tool nsgo test ./pkg/input/`: `TestTouchLayoutSkinsRoundTrip` parses, validates and re-encodes a skinned layout byte for byte; `TestTouchLayoutRefusesBadSkins` covers a missing idle, regions a kind does not take, a stick without a knob and bad atlas paths; `TestTouchControlsDrawSkinRegions` checks the exact regions and destination rectangles for idle and pressed states (including a trimmed region and the moved knob) with no vector op, and that clearing the regions brings the vectors back; `TestTouchControlsSkinAPluginKind`, `TestTouchControlsSetSkinRegionsRefusesMissingRegions`, `TestTouchControlsDrawNodesDrawsNothing` and `TestTouchControlsUnknownIconFallsBack` cover the rest. `testdata/touchkit.touch.yaml` runs through the format conformance test.
- `go run ./tools/gameschema -check` confirms `touchlayout.v1.json` and `schemadocs/docs.json` match the Go types.
