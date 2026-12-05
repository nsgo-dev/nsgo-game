# Agent Note: Spline IK cutscene track

Status: implemented

## Problem

Agents that author 3D scenes as text and pose them with `cutscene.NewTimelinePlayer` could rig chains of scene objects only with the three-joint `ik` track, so a tail, rope or snake that follows a curve had to be hand-keyed joint by joint (#3262).

## Decision

A built-in `kind: splineik` track names a `chain` of at least two scene objects, root first, each the direct child of the one before. Each clip names a Path3D `path`, a root arc length `distance` (default 0) and an optional `toDistance` the root moves to over the clip with `easing`; `easeIn` and `easeOut` blend as on `ik` clips, and `hold` is refused. `distance` and `toDistance` count as ik clip fields (`hasIKClipFields`), so every other track kind refuses them, and a splineik clip refuses every field of another kind.

The player resolves the path once through `ensurePath3D`, whose `path3DCurve` gains `Length`, `PointAtDistance`, `TangentAtDistance` and `Closed` to satisfy `anim3d.SplineIKCurve`. Each frame it reads the chain's rest positions from the joints' local transforms in the root's parent space, maps them to the world (where the path and its arc lengths live), fits them with `anim3d.SolveSplineIK`, maps the fit back, writes the root's local position and gives every joint but the tip the shortest-arc rotation, in its parent's space, that turns its bone onto the fitted direction. Joints other than the tip must scale every axis alike so a rotation keeps the bone's length; `NewTimelinePlayer` and `game check` refuse them otherwise, as well as missing chain objects, broken parent links and paths that are not Path3D objects, with `tracks[i].chain[k]` and `tracks[i].clips[j].path` field paths. The root position and those rotations are restored to their construction values at the start of every frame, so `Seek(t)` equals stepping to `t`. The track is solved after the `ik` tracks and before cameras, so a chain ancestor moved by an actor track in the same frame is followed.

## Alternatives considered

- A game-registered custom track: authored cutscenes would not be portable and `game check` could not validate the chain or the path.
- Solving in the root's parent space with the path mapped there (as `solveIK` maps its goal): arc lengths would then be in the parent's units, not scene units, under a scaled ancestor. Solving in world space keeps `distance` in scene units and gives the same result under similarity transforms.
- Driving the track from `ik`'s file-order loop: interleaving with `ik` tracks by file position would need one runtime list for two kinds; no case needs a splineik chain to feed an `ik` goal in the same frame, so the splineik tracks run as their own pass after `ik`.

## Verification

`go tool nsgo test ./pkg/cutscene ./pkg/tooling/assetcheck ./pkg/tooling/refs` covers the issue's repro chain lying on the path with rest bone lengths at several seek times, the slide from `distance` to `toDistance`, `Seek` matching stepping, `Reset`, blending from the unposed chain, an ancestor moved by an actor track, a scene document without nodes, every `Parse`, `NewTimelinePlayer` and `game check` refusal, byte-for-byte encode round trip, `CutsceneObjects` listing the chain, and golden renders of the repro through `scenemodel.Renderer` on the software GPU at 0s (laid along the curve) and 2s (slid along it).

## Consequences

Roll from Path3D `tilt`, a path that moves during playback, stretch-to-fit and glTF skeleton bones remain out of scope, as #3262 states.
