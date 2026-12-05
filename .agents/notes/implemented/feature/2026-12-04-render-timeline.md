# Agent Note: Reusable renderers for timeline frame export

Status: implemented

## Problem

`game render` could render one scene image, but it could not pose a 3D scene with a timeline or export a deterministic frame sequence (#3191). `scenemodel.RenderImage` built the scene and opened a software device on every call, so it could neither render a scene a `cutscene.TimelinePlayer` had posed nor afford one build per frame. Since #3236, `RenderImage` also renders graded scenes through a `PostTarget`; the 2026-12-05 HDR post target note left that path rebuilt per call pending this issue.

## Decision

`scenemodel.ImageRenderer` owns one software device, one `Renderer` and, on the HDR path, one `PostTarget` for an already-built scene. `NewImageRenderer` takes the HDR path under the same rule as `RenderImage` (`HDR` set, or `environment.adjustments` with lit shading) and keeps its refusals: unlit HDR and a sample count the pipelines did not get. `Camera` reads the camera `CameraID` or the active camera selects from the built nodes at render time, and `Render(cam)` draws the current pose from any camera, which is how a timeline's own camera reaches the image. `RenderImage` keeps its signature and output and is now build, camera, one `Render`.

`game render` gains `-timeline`, `-time`, `-fps` and `-frames`. The timeline path builds the scene once, seeks the player before each frame and renders from `TimelinePlayer.Camera3D` when the cutscene has a camera track or `blendOut`, because those pose the player's camera rather than a scene node; otherwise, or when `-camera` names an object, the camera is read from the nodes the seek just posed. Frame `k` (from 1) is posed at `k/fps`, matching `gamedebug.RecordMovie`, which writes frame `k` after stepping `k` frames, so it is byte-identical to a `-time k/fps` render. `-time` accepts seconds or a fraction, both rounded to the nearest nanosecond by the same function as the sequence. Flags that would otherwise be ignored are refused: `-time` with `-frames`, `-fps` without `-frames`, and `-frames` without an explicit `-out` directory. The timeline path goes through `projectPath` like the scene argument and is passed as `CutscenePath`.

## Alternatives considered

- Rebuild through `RenderImage` for every frame. Rejected because model loading, GPU uploads and renderer creation dominate a sequence, and a rebuilt scene loses the pose the player wrote.
- Pose frame `k` at `(k-1)/fps`, so the first frame shows the timeline's start. Rejected because it contradicts the movie convention and the issue's parity rule; `-time 0` still renders the start.
- Always render from `TimelinePlayer.Camera3D`. Rejected because without camera tracks it returns a snapshot taken when the player was created, which ignores an actor or animation track that moves the camera node.
- Use `-time` as the start offset of a sequence. Rejected as a second meaning for one flag; the combination is refused instead.

## Consequences

Library callers can render a built scene repeatedly, graded or not, and must `Close` the renderer. CLI users can preview cutscenes from the shell. `internal/gamecli` keeps a package variable for the build function so a test can prove the scene is built once per run.

## Verification

`TestImageRendererRendersBuiltSceneRepeatedly` renders a plain and a graded scene repeatedly through one renderer, checks each frame equals `RenderImage`, and checks a moved node changes the frame. `TestRenderTimelineWritesSequence` renders a camera-track pan as a four-frame sequence, parses `movie.yaml` with `ParseMovieManifest`, checks consecutive frames differ, checks frames 1, 2 and 4 against `-time` renders written as fractions and seconds, and counts one build per run. `TestRenderTimelineRejectsInvalidFlags` covers the refused combinations, a video cutscene and a timeline outside the project.
