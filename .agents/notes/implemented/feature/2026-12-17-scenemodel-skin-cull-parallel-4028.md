# Agent Note: scenemodel culls skinned parts before posing them and skins the rest in parallel

Status: implemented

## Problem

`Renderer.poseSkinnedParts` skinned every visible skinned part whose joints moved, one after another on the render goroutine, before culling, because the directional shadow fit, culling and probe sampling read the posed bounds ([skinning](2026-12-05-scenemodel-skinning-3192.md)). A scene with dozens of animated characters paid their full skinning every frame whether or not they were on screen: in the reporting app about 70% of the frame, and nearly as much with most characters off screen as with all of them in view (nsgo-dev/nsgo-game#4028).

## Decision

- **Cull before posing.** `poseSkinnedParts` computes each part's joint matrices first and bounds its vertices without skinning them (`skinReach`): each skinned vertex is a weighted average of its joints' transforms of it, so it lies in the union of every joint's transform of the box of rest vertices that joint moves with a non-zero weight (`partSkinState.jointRest`, measured once per rest positions slice). Morph targets widen every box by the sum of each weight's magnitude times its target's largest displacement per axis. A part with a negative normalized weight gets no box and is always posed.
- **What can see a part** (`skinCuller.sees`): the camera frustum, extracted and widened by `ExtraCullMargin` exactly as `render3d.Queue` culls; for a shadow-casting drawable, the shadowed directional light, as the box swept without end along the light's direction (it misses only when the box is wholly outside a frustum plane the light carries it no closer to), and every shadowed point, spot and area light, as a sphere of its range. A shadowed local light without a range makes every caster visible. Shadow tests widen the box by `shadowReachPad` (10% of its largest side) for filter taps and normal bias past the geometric shadow edge.
- **Parts of one drawable are posed or culled together**, so a WorldSpace skin's collider and `LocalBounds` never mix poses.
- **A culled part** (`partSkinState.culled`) keeps its last pose, reports its reach box from `partBounds`, so culling rejects it and the shadow fit includes it, and is skipped by every shadow pass in `RecordShadows`, so its stale vertices draw nowhere. Whether a part is culled, and the bounds it reports, depend only on the current frame's state, not on what was drawn before, so output stays deterministic.
- **Parallel skinning.** The parts that need skinning (joints or morph weights moved) run `skinMeshCPU`, which writes only their own `partSkinState`, over `min(GOMAXPROCS, parts)` goroutines when they hold at least `skinParallelMinVertices` (4096) vertices together. Joint matrices are computed serially first, since `scene3d.Node.WorldMatrix` caches lazily. GPU writes (`writeSkinnedMesh`) and the WorldSpace bounds and collider sync stay on the render goroutine.
- **Stats.** `render3d.RenderStats.SkinnedParts` and `SkinCulledParts` report the parts skinned and culled in the frame; `prepare` copies them into the plan's stats after the queue builds it.
- `prepare` reads the scene's shadow lights once, before posing, and reuses them for the shadow setup.

## Alternatives considered

- **Last posed bounds transformed by the node** (the issue's first suggestion): free, but joint motion such as root motion or a swinging limb can carry a part into view while its old box is still outside, so it would draw its old pose for a frame; `skinReach` costs one box transform per influencing joint and is conservative for any pose.
- **`render3d.SkinnedBounds` over the whole mesh**: also conservative and needs no per-joint boxes, but transforms the entire bind box by every joint, which for a limb rotated far from its rest pose is several times larger than the character and keeps off-screen parts near the view posed.
- **Decide shadow casters after the shadow maps are fit**, from the actual cascade and tile matrices: tighter, but it needs a second posing pass after the fit, and the fit itself reads the bounds of the parts not yet decided.
- **Keep culled parts in the shadow passes with their stale pose**: needs no change to `RecordShadows`, but the stale vertices can then cast a visible shadow where the part no longer is, and the decision would depend on history.

## Consequences

- **Benefits**: an off-screen crowd costs its joint matrices and a box transform per joint instead of skinning every vertex; the skinning that remains scales with cores.
- **Costs and known limits**: the reach box is looser than the posed box, so parts just outside the view are posed more often than strictly needed, and the shadow fit uses the looser box for culled parts. A culled WorldSpace skin's collider and `LocalBounds` keep the pose it last drew until it is posed again; `Built.UpdateSkinBounds` gives an exact one. An edit in place to a part's rest positions is not seen by the cached joint boxes until the positions slice changes. Shadow layer masks are ignored, which only poses more. Revisit if games need off-screen colliders to follow the pose every frame.

## Verification

`pkg/scenemodel/skin_cull_internal_test.go`: `TestSkinCullSkipsPartsOutOfView` requires only the cylinder in view to be skinned, the one 500 m away to be culled with bounds at its joints' reach, and that one to hold exactly its current pose on the frame the camera turns to it. `TestSkinCullKeepsShadowCasters` requires a cylinder above the view under a sun shining down and one inside a shadowed point light's range to be posed, and ones below the view and far from every light to be culled; it fails with either shadow test removed. `TestSkinCullParallelMatchesSerial` skins eight cylinders over four goroutines and requires serial-identical vertices inside each reach box. `TestSkinCullingAndPickingBoundsFollowPose` (`envelope_skin_test.go`) still requires a WorldSpace leg swung into view from a culled rest pose to be drawn and picked at its pose. `BenchmarkPrepareSkinnedCrowd` compares all in view, most off screen and hidden.
