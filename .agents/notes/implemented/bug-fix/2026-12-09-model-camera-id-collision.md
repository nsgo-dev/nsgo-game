# Agent Note: Model camera IDs that never collide

Status: implemented

## Problem

`modelCameraID` (`pkg/scenemodel/build.go`) wrote a glTF camera node as `<object>/<name>` whenever its trimmed name was non-empty and unique among camera nodes, and as `<object>/#<index>` otherwise, without checking the name against the index form. A camera named `#5` and an unnamed camera on node 5 both became `<object>/#5`. `appendModelCamera` only rejects IDs that clash with scene objects, so both landed in `Built.Cameras` under one ID, and `cutscene.TimelinePlayer`, which keys model cameras by ID, kept only the later one for `useCamera`. A name with a `/` gave an ID that reads as a child path. This is the camera half of the naming problem nsgo-dev/nsgo-game#3647 fixes for `Model.NodeID` (#3652).

## Decision

- `modelCameraID` keeps a camera's name only when it is non-empty, does not start with `#`, has no `/`, and no other camera node of the model has it. Every other camera is `<object>/#<index>`. A kept name never has the index form and kept names are unique, so no two camera nodes of one model share an ID.
- A camera whose name is kept is still `<object>/<name>`, so existing scenes and cutscenes keep working.
- `assetcheck` mirrors the rule where it lists a model object's camera IDs for `useCamera` targets (`pkg/tooling/assetcheck/cutscene.go`), so the two lists cannot drift.
- `assetcheck` accepts a model camera as a `useCamera` target only by that exact ID (`checkUseCameraTarget`), as `TimelinePlayer` looks it up. A node path that reaches a camera node under another spelling (`body/#0` for the camera `body/ShotCam`, or `body/a/b` for the camera `body/#3`) is reported with the ID to use (nsgo-dev/nsgo-game#3659). Scene objects with a `camera` block are still resolved as objects.
- `docs/en/scenemodel.md` and `docs/zh/scenemodel.md` state the rule where they describe model camera IDs.

## Alternatives considered

- Escape `#` and `/` in camera names: it keeps such cameras addressable by name, but adds an escape syntax that every reader of object IDs would have to learn, for names glTF exporters rarely produce, while the index form already exists.
- Fail the build when two camera IDs collide: a glTF file comes from another tool, and its node names are not ours to refuse.

## Consequences

- A camera whose name starts with `#` or contains `/` now has a `#<index>` ID, which changes when nodes are reordered in the glTF file, as for unnamed and duplicate cameras.
- A `useCamera` target that worked as a node-path alias of a camera node now fails `game check`; it never played at runtime, and the message names the ID that does.
- Testing: `TestModelCameraIDsNeverCollide` builds a model whose camera names include `#0`, `#5`, `#`, `a/b`, blank and duplicate names and pins every camera's ID, requiring them all to be distinct; `TestModelCameraNamedLikeAnIndex` is the issue's repro. Both fail before this change. `TestCheckCutsceneUseCameraRequiresModelCameraID` (`pkg/tooling/assetcheck`) checks named, unnamed, `#5`-named and `a/b`-named cameras by ID and by node path, a node without a camera, and a scene camera object.
