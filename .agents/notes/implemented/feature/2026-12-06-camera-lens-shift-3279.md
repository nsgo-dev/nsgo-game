# Agent Note: Camera lens shift applies in Projection.FullMatrix using Blender's larger-dimension convention

Status: implemented

## Problem

Scene authors and headless renderers need off-axis projection (architectural two-point perspective where verticals stay parallel, off-center subject framing, and horizon shifts) without rotating the camera (#3279). `scene3d.Projection` only built symmetric matrices via `math3d.Perspective` and `math3d.Ortho`, `math3d` had no off-center perspective builder, and `sceneformat.Camera3DDoc`, `scenemodel.Camera`, `cutscene.TimelinePlayer`, `mcp3d.Camera`, and the editor frustum gizmo had no shift fields.

## Decision

`math3d` adds `PerspectiveOffCenter`, `PerspectiveOffCenterZO` ([0, 1] depth) and `PerspectiveOffCenterNO` ([-1, 1] depth), matching the existing `Perspective*` trio and taking near-plane bounds `(left, right, bottom, top, near, far)`.

`scene3d.Projection` gains `ShiftX, ShiftY float32` following Blender's convention: a fraction of the larger frame dimension `s = 2 * max(halfW, halfH)`, where positive `ShiftX` moves the window right (subjects move left on screen) and positive `ShiftY` moves the window up (subjects move down on screen). `Projection.effective` replaces non-finite shifts with `0`, `Projection.Lerp` blends `ShiftX` and `ShiftY` linearly, and `Projection.FullMatrix` keeps the exact existing `math3d.Perspective` / symmetric `math3d.Ortho` path when both shifts are zero so zero-shift matrices remain bit-for-bit identical. When either shift is non-zero, `FullMatrix` offsets the near-plane or view-plane bounds by `ShiftX*s` and `ShiftY*s`. Applying the shift in `FullMatrix` ensures it runs before `Projection.Region` crops clip space (see [projection render region](./2026-12-05-projection-render-region-3280.md)) and keeps full-frame decisions (LOD coverage, cascade fitting) aligned with the shifted frame.

`sceneformat.Camera3DDoc` adds optional `*float32` fields `shiftX` and `shiftY` (nil = 0, finite, valid on both perspective and orthographic cameras, no scene format version bump), with `EffectiveShiftX`/`EffectiveShiftY`, `Clone`, field-path validation, 3-way merge (`merge.go` and editor `applyCamera3DFieldFrom`), and updated `scene.v4.json` schema. `scenemodel.Camera.SceneCamera` and `cutscene.TimelinePlayer.camera3DFromDoc` copy the shift onto the built `scene3d.Camera`, so `scenemodel.Renderer` and cutscene `useCamera` clips carry shift automatically. `mcp3d.Camera` serializes `shiftX`/`shiftY` and `sanitizeCamera` zeroes non-finite shifts. `pkg/editor/handles3d.go` shifts the camera frustum preview rectangle and `view3DCam` look-through projection/raycasting to match.

## Alternatives considered

- Expressing `ShiftX` in fractions of width and `ShiftY` in fractions of height independently: simpler per-axis formulas, but breaks Blender parity where a single unit of shift corresponds to the same physical sensor displacement in X and Y regardless of aspect ratio.
- Applying shift as a post-multiply clip-space offset inside `Projection.Matrix` instead of inside `Projection.FullMatrix`: would avoid adding `math3d.PerspectiveOffCenter*`, but would either exclude shift from `FullMatrix` (breaking LOD and shadow cascade fitting for shifted cameras) or lose a general off-center perspective matrix builder in `math3d`.
- Bumping scene format to version 5 for `shiftX`/`shiftY`: unnecessary because both fields are optional with default 0, preserving full compatibility with existing v4 scenes.

## Consequences

Every downstream consumer that reads `Camera.ProjMatrix()`, `ViewProj()`, `Frustum()`, `ScreenRay()`, `WorldToScreen()`, `FullProjMatrix()`, or `FullViewProj()` gains lens shift automatically with zero renderer shader changes. Zero-shift projections have zero floating-point drift relative to existing callers. Cutscene camera clips do not yet animate shift independently of `useCamera`; per-clip shift keyframes remain a follow-up if needed. Tests cover `math3d.PerspectiveOffCenter*`, `scene3d` zero-shift bit-equality, `WorldToScreen`/`ScreenRay` round-trips across landscape/portrait/square viewports, frustum culling, `Lerp`, `Region` composition, `sceneformat` parse/validate/encode/merge, `cutscene` `useCamera` and `blendOut`, `mcp3d` serialization, editor look-through projection, and golden software renders of the repro scene at `shiftY: 0` and `shiftY: 0.25`.
