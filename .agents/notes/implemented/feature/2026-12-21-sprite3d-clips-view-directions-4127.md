# Agent Note: sprite3d clips, one-shot playback and camera-facing direction bands

Status: implemented

## Problem

A scene's `sprite3d` record could only loop through every cell of its frame grid (`nsgo-dev/nsgo-game#4127`). Game sheets hold several clips (idle, walk, attack), and 2.5D characters and animated impostors hold one band of cells per view direction, so a scene could neither play one clip, play a clip once, nor show the view that matches where the camera stands. Kiln's `animimpostor` had to fall back to the front view.

## Decision

`sceneformat.Sprite3DDoc` gains optional fields whose zero values keep the old behavior, so existing scenes, their encoding and their goldens do not change:

- `range: [first, count]` and `loop` (a `*bool`, so `loop: false` is the only spelling that changes anything) choose the clip. Cells are numbered in reading order **within one direction's band**, so one `range` or `Play` call drives the same clip in every direction.
- `directions: N`, `directionAxis: rows|columns`, `directionOffset` (radians) and `mirror` describe the bands. `Sprite3DDoc.StoredDirections` is the single place that says how many bands the sheet holds (`N`, `N/2+1` with mirror, 1 without directions); `sceneformat` validation and `scenemodel` both use it. Validation requires frames, an even `N` with `mirror`, rows (or columns) that split evenly into the bands, and a `range` inside one band, and rejects `directionAxis`, `directionOffset` and `mirror` without `directions >= 2`.

`scenemodel.Sprite3D` picks the cell at draw time:

- **Direction convention**: direction 0 is the view from the node's local **+Z** side, which is the side a `billboard: fixed` sprite faces and the front of a glTF model, and indices rise as the camera circles counterclockwise seen from above (toward local +X), each direction centered on its angle (`round`, not `floor`). `directionOffset` moves the center of direction 0. The engine's `Vec3Forward` is -Z, but a sheet's "front" view is the one drawn facing the viewer, so +Z keeps impostors baked from glTF models and fixed sprites consistent; a baker that renders from elsewhere sets `directionOffset`.
- **Camera input**: `Direction(cam)` uses the camera position relative to the node for perspective cameras and the reversed view direction for orthographic ones, as `render3d`'s billboard axes do, and falls back to the reversed camera up vector when the camera is straight above or below. `ValueFor(cam)` is what `Renderer.prepareBillboards` and `lightbake.cameraBillboards` call; `Value()` stays as direction 0 for callers without a camera.
- **Mirror**: direction `d > N/2` draws band `N-d` with `FlipH` toggled, so it composes with the object's `flipX`.
- **Run-time clips**: `Play(first, count, loop)` stores the clip with the current `Time` as its start, leaves `Doc` unchanged, and clamps out-of-range arguments (`count <= 0` plays through the last cell) rather than returning an error, since it is called from game code every time a state changes. `Frame()` keeps its meaning (the cell for direction 0); `Cell(dir)` gives any direction's cell.

## Alternatives considered

- **Direction 0 on the -Z side, the engine's forward** — matches `math3d.Vec3Forward`, but a fixed sprite would show its direction-0 image only from behind, and glTF-baked impostors would need a `directionOffset` of π in every scene.
- **Stored directions equal to `directions` even with `mirror`** — simpler arithmetic, but it would not halve the sheet, which is the point of mirroring.
- **Number `range` cells across the whole grid** — one index space, but a clip in an 8-direction sheet would need eight ranges, and `Play` could not switch a clip without knowing the direction.
- **Store `Play`'s clip in `Doc`** — one source of truth, but `Doc` is the record the sprite was built from, and editing it at run time would leak into anything that saves or diffs the scene.

## Consequences

- **Benefits**: scenes play single clips and one-shots, directional sheets read as 3D from any camera, and game code switches clips without touching the document.
- **Costs and known limits**: the direction is chosen per sprite per frame by yaw only; pitch views (top-down rows) are not modeled. The editor inspector does not yet show the new fields, though it preserves them. A one-shot clip has no completion callback; games compare `Frame()` or `Time` themselves.

## Testing

`pkg/sceneformat/sprite3d_clip_test.go` covers round-trip encoding, unchanged encoding of old records, `ObjectDoc.Clone` deep-copying `loop`, and every validation error. `pkg/scenemodel/sprite3d_clip_test.go` covers a 4x2 sheet with `range: [4, 4]` looping and one-shot, `Play` restart and clamping, a full camera orbit visiting all eight rows (perspective, orthographic, turned object, `directionOffset`, columns layout, camera straight above), mirror bands and flips, and a software render where the same sheet shows its top row from the front and its bottom row from behind.
