# Agent Note: cutscene animation and activation tracks in 3D timelines

Status: implemented

## Problem

`TimelinePlayer.applyPose` returned from its 3D branch after `applyPose3D` (actors, camera, dialogue), control particles, nested cutscenes and custom tracks, so `animation` and `activation` tracks were parsed, loaded and then never evaluated in a 3D timeline. Even if they had run, `applyAnimNumeric` wrote only `sceneformat.ObjectDoc` fields and `evalActivations` only the object's alpha, neither of which a `scenemodel.Built` scene or a game's own `scene3d.Node` reads at runtime. `docs/en/cutscene.md` lists both kinds as driven in 3D (#3085).

## Decision

Both kinds run in 3D with the 2D semantics, inside `applyPose3D` after actors and before camera tracks, so a camera targeting an animated node sees its animated position:

- Each animation or activation target is prepared by `trackObject3D`: its node is resolved through `Scene3DTarget.Node` (then `Built.Objects`), a node with no object in the scene document gets a private `ObjectDoc` built from its local transform, and the object and the node's `Visible` are snapshotted.
- Every pose first restores the touched objects (as 2D does) and the local transform of every animation-touched node, so `hold: false` and `Seek` backwards are exact.
- Animation clips still blend on the `ObjectDoc` through `applyAnimNumeric`, so `easeIn`, `easeOut`, `hold`, multi-clip blending and component fields behave exactly as in 2D. After all clips blend, the channels each target received are copied onto its node: `x`/`y`/`posZ` to `Local.Pos`, `scaleX`/`scaleY`/`scaleZ` to `Local.Scale`, and any of `rotX`/`rotY`/`rotZ` rebuilds `Local.Rot` from all three fields with `sceneformat.ObjectLocalTransform3D` (`Rz * Ry * Rx`), so axes no clip animates keep the object's value.
- Activation tracks keep writing the object's alpha and additionally set `Node.Visible`; the initial active state and `Reset` use the node's initial visibility when the target has a node.

Only channels that received a value are written to the node, so a node whose game-side position differs from its scene document is not pulled back to the document's values on axes the cutscene does not animate.

## Alternatives considered

- Refuse `animation` and `activation` tracks against a `Scene3DTarget` at load time and mark them 2D-only (option 2 in the issue): simplest and honest, but the docs already promise both kinds in 3D, and moving props and toggling them are the usual job of these tracks in a 3D cutscene.
- Keep a separate per-node channel state (position, Euler angles, scale) decomposed from `Node.Local` instead of blending on the `ObjectDoc`: avoids synthesizing documents, but duplicates the whole blending path and decomposing the scene's rotation into Euler angles can pick a different branch than the authored `rotX`/`rotY`/`rotZ`, which turns a one-axis animation into a different orientation. The document holds the authored angles, so it is the base; decomposition is used only for nodes that have no document.
- Rebuild the whole `Node.Local` from the `ObjectDoc` after animation: one line, but it teleports a game-positioned node to its document position on every axis.

## Consequences

3D cutscenes can move, rotate, scale, show and hide props through the same YAML as 2D ones. Rotation channels on an actor target compose with the actor's yaw through the object's `rotY`, which `writeActor3D` keeps in sync. Properties without a 3D node or surface counterpart (2D `rotation`, origin, flips, `sprite.frame`) still change only the `ObjectDoc`; `alpha` and `material.*` drive 3D part materials per [material animation tracks](../architecture/2026-12-06-material-animation-tracks.md).

## Testing

- `TestTimeline3DAnimationAndActivationTracksDriveNodes` is the issue's repro: a `rotZ` animation rotates the node after `Seek` and during `Update` and holds at the end, the activation track hides the node outside its clip and calls `OnActivation` on each change after `Seek` and during `Update`, and `Reset` restores both.
- `TestTimeline3DAnimationTrackChannelsHoldAndEase` drives a node with no scene object, checks that untouched axes and scales are kept, that `easeIn` blends, and that the node returns to its initial transform after a clip without `hold` and on `Reset`.
