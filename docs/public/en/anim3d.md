---
title: anim3d
description: Play, blend and retarget skeletal clips, with IK, root motion and state graphs.
group: 3D & Real-Time
order: 102
---

`game/anim3d` provides 3D skeletal animation driven on `gameloop.Loop`'s fixed steps: glTF 2.0 node and skin playback (`Player`, `ClipFromGLTF`), pose state machines with cross-fade transitions, 1D/2D blend spaces with foot-phase synchronization, bone-masked override and additive layers, timed and ranged clip events, paired two-character animations (`PairPlayer`), two-bone and FABRIK inverse kinematics, and root motion extraction and warping.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/anim3d"
```

All joint transforms follow [math3d](math3d.md) conventions (right-handed Y-up).

## Playing glTF animations

Create a `Player` from any loaded `*gltf.Document` to advance translation, rotation, scale, and morph-target weight channels on `gameloop.Loop.Update` fixed steps without mutating the shared document. Multiple players can animate the same `*gltf.Document` independently at different clips or timestamps:

```go
player, err := anim3d.NewPlayer(doc)
if err != nil {
	return err
}
if err := player.PlayByName("Walk"); err != nil {
	return err
}

// In gameloop.Loop.Update:
player.Step(dt)
player.ApplyToScene(scene)            // optional: sync named nodes in scene3d.Scene
joints, err := player.SkinMatrices(0) // joint matrices for skinned rendering
_ = joints
```

`Player` evaluates `STEP`, `LINEAR` (with shortest-path quaternion Slerp), and `CUBICSPLINE` (Hermite spline with normalized rotations) interpolation modes directly from the glTF channels, preserving matrix-authored non-animated nodes (such as COLLADA `Z_UP` roots). It provides `Play`, `PlayByName`, `Crossfade`, `CrossfadeByName`, `Pause`, `Stop`, `Seek`, `SetLoop`, `SetLoopMode`, `LoopMode`, `SetSpeed` (including negative values for reverse playback; with `Loop` false, `Play` and `Crossfade` start a reversed clip at its `Duration` and play back to `0`, and flipping `Speed`'s sign while playing at a clamped end jumps to the opposite end), `Time`, `Duration`, `Playing`, `LocalTransforms`, `WorldTransforms`, `MorphWeights`, `PointerPose`, `RestPointerPose`, `PointerValue`, `SkinMatrices`, `SkinMatricesForNode`, `ApplyToScene`, and `ApplyToNodes`. `Player` also implements `PoseSampler` via `Update` and `Pose`.

`KHR_animation_pointer` channels (`gltf.Animation.Pointers`) are evaluated alongside TRS and morph channels without mutating the shared `*gltf.Document`: `Player.PointerPose()` returns the current evaluated `[]gltf.PointerSample` values (crossfading missing tracks smoothly against the document's rest values and restoring rest values on `Stop`), `Player.PointerValue(pointer)` reads a single JSON pointer, and `ClipFromGLTF` preserves pointer tracks on `Clip.Pointers` (node `translation`, `rotation`, `scale` and `weights` pointers also drive `Pose.Joints` and `Pose.Morphs`, as in `Player`; a node's `KHR_node_visibility` `visible` pointer, a bool, steps between keys and rests at the node's loaded visibility) so `StateMachine`, `BlendSpace1D`/`2D`, `LayerStack`, and `ModifierStack` carry `Pose.Pointers` (`Pose.PointerSamples()`). Apply evaluated samples to live materials, UV transforms, lights, cameras, and nodes with `(*scenemodel.Model).ApplyPointers` or `(*scenemodel.Built).ApplyPointers`.

`SkinMatrices(skinIndex)` computes glTF 2.0 joint matrices normalized by the skinned mesh node's inverse world transform (`inverse(worldMatrix[meshNode]) * worldMatrix[joint] * inverseBindMatrix[i]`), so bind-pose joints evaluate to identity matrices even under rotated root nodes.

To feed glTF clips into `StateMachine`, `BlendSpace1D`, `BlendSpace2D`, `LayerStack`, or root motion extraction, convert them with `ClipFromGLTF` or `ClipsFromGLTF`. Unanimated TRS components on targeted nodes are seeded from each node's rest transform so bone offsets stay intact, untargeted nodes are omitted from `Tracks` so bone-masked layers leave them untouched, and any timed events in glTF `extras` (`events` or `nsgo_events`) are attached automatically — non-object `extras` and unrelated keys are ignored, while malformed event entries return a `*loaderr.Error` naming the animation index.

The first override layer of a graph uses the model bind pose for unkeyed joints, so a face-only state preserves skeletal offsets.

Graphs bound to a glTF model sample STEP and CUBICSPLINE joint channels with the Player interpolator. Standalone `ClipFromGLTF` still extracts editable keys with linear translation and scale and spherical rotation interpolation.

`Pose.Morphs[node].Weights` exposes shape values in glTF target order. Clip sampling retains STEP, LINEAR and CUBICSPLINE interpolation for weights. A missing channel contributes the node or mesh default in a state transition, while a layer with no channel leaves the underlying expression untouched. Masks use the mesh node's index. When applying a new graph pose to a model, restore defaults on nodes that leave the sparse map.

## Clips, state machines, and blend spaces

Build a `StateMachine` whose states sample single `*Clip`s, `*BlendSpace1D` (for example idle -> walk -> run by speed), `*BlendSpace2D` (directional strafing), or any custom `PoseSampler`:

```go
// Locomotion clips cycle, so mark them looping; a blend-space sample whose clip has Loop false plays once and holds its last frame.
idleClip.Loop, walkClip.Loop, runClip.Loop = true, true, true

loco := anim3d.NewBlendSpace1D(
	anim3d.BlendSample1D{Param: 0.0, Clip: idleClip},
	anim3d.BlendSample1D{Param: 2.0, Clip: walkClip, FootPhaseOffset: 0.0},
	anim3d.BlendSample1D{Param: 6.0, Clip: runClip, FootPhaseOffset: 0.0},
)
loco.ParamName = "speed"

sm := anim3d.NewStateMachine("locomotion")
sm.AddState(anim3d.State{Name: "locomotion", Blend1D: loco, ParamName: "speed"})
sm.AddState(anim3d.State{Name: "jump", Clip: jumpClip})
sm.AddTransition(anim3d.Transition{
	From:          "locomotion",
	To:            "jump",
	BlendDuration: 120 * time.Millisecond,
	When:          func() bool { return sm.Param("airborne") > 0.5 },
})

// In gameloop.Loop.Update:
sm.SetParam("speed", moveSpeed)
pose := sm.Update(dt)
_ = pose
```

`BlendSpace1D` and `BlendSpace2D` advance a shared normalized phase (`[0, 1)`) using weighted cycle speeds and per-sample `FootPhaseOffset` so blending between clips of different lengths avoids foot skating.

A sample whose clip has `Loop: true` wraps with the shared phase; a clip with `Loop: false` plays once from the blend space's last `Reset` and holds its final frame, and fires each of its events once. Samples placed at the same parameter (or the same 2D point) split that position's weight equally, so none of them is shadowed.

`StateMachine.Update(0)` is a paused step: it returns the current pose without advancing time or starting conditional transitions. A state with a negative `Speed` plays backward and fires the events it crosses in reverse order: entering a non-looping clip state (`Loop: false`) with negative `Speed` starts at `Duration` and plays back to `0` (looping clips start at `0` and wrap backward), and replacing the active non-looping clip state with an opposite-sign `Speed` while parked at a clamped end jumps to the opposite end. When the two states of a crossfade share one blend space or sampler, it advances once per step.

## Bone-masked layers and additive clips

Combine a base locomotion sampler with upper-body actions or additive recoil/breathing using `LayerStack` and `BoneMask`:

```go
upperMask := anim3d.NewBoneMask(jointCount, 0)
upperMask.SetBranch(jointParents, spineJoint, 1.0)

stack := anim3d.NewLayerStack(jointCount)
stack.AddLayer(anim3d.AnimLayer{Name: "base", Mode: anim3d.LayerOverride, Weight: 1, Sampler: sm})
stack.AddLayer(anim3d.AnimLayer{Name: "aim", Mode: anim3d.LayerOverride, Weight: 0.9, Mask: upperMask, Clip: aimClip, Loop: true})
stack.AddLayer(anim3d.AnimLayer{Name: "recoil", Mode: anim3d.LayerAdditive, Weight: 0.6, Mask: upperMask, Clip: recoilClip, ReferencePose: &idleRef})

finalPose := stack.Update(dt)
_ = finalPose
```

When a layer plays a `Clip`, only the joints the clip has a track for take part: an override layer leaves the other joints at the pose below it and an additive layer adds nothing to them. `BlendPosesMasked` likewise keeps base joints the overlay pose does not have, and `MakeAdditivePose` gives them the identity delta.

For manual composition, use `BlendPoses`, `BlendPosesWeighted`, `BlendPosesMasked`, `MakeAdditivePose`, and `ApplyAdditivePose`.

### Clip utilities and ping-pong looping

- **`LoopMode` (`LoopOnce`, `LoopRepeat`, `LoopPingPong`)**: set `Clip.LoopMode` or call `Player.SetLoopMode` to play once, repeat, or oscillate forward and backward (`0 -> Duration -> 0`) without breaking `Loop bool` compatibility (`Clip.EffectiveLoopMode` resolves `LoopMode` first and falls back to `Loop`). `CollectClipEventsWithMode` and `EventDispatcher` fire events in playback direction across ping-pong reversals without double-firing at `0` or `Duration`.
- **`Subclip(clip, name, startSec, endSec)`**: slices TRS, morph, `KHR_animation_pointer` channels (including exact Hermite `CUBICSPLINE` tangent subdivision), and clip events into `[0, endSec - startSec]` with interpolated boundary keyframes at `startSec` and `endSec`.
- **`MakeClipAdditive(clip, refTime, refClip...)`**: converts a clip into additive deltas relative to `refTime` (using `refClip[0]` when provided, or `clip` itself), computing `q_delta = q(t) * q_ref^-1` so applying the result through `ApplyAdditivePose` or `LayerAdditive` reproduces the original pose.

## Clip events

Attach timed `ClipEvent` markers (`Time`, `Duration`, `Name`, `Payload`, `Data`) to clips directly via `clip.AddEvent` or load them from glTF `extras` (`LoadEventsFromGLTFExtras`) or versioned JSON sidecar files (`LoadEventsSidecar` / `MarshalEventsSidecar`):

```go
walkClip.AddEvent(anim3d.ClipEvent{Time: 0.25, Name: "footstep", Payload: "left"})
sm.SetEventWeightThreshold(0.5) // suppress events from low-weight cross-fading states
sm.OnEvent(func(ev anim3d.FiredEvent) {
	if ev.Event.Name == "footstep" {
		playFootstepSFX(ev.Event.Payload)
	}
})
```

An event with a positive `Duration` is a ranged notify, such as a hitbox or a motion-warping window, from `Time` to `Time + Duration` (clamped to the clip's end). Playback fires it as two edges, `FiredEvent.Phase` `EventBegin` when it enters the range and `EventEnd` when it leaves, each once per pass across loop wraps and steps of any size; backward playback, including the reverse half of a `LoopPingPong` cycle, enters at the range's end. Instant events fire as `EventInstant`. `CollectClipEventEdges` returns the edges one step crosses, while `CollectClipEvents` reports each event once, on entry.

A `StateMachine` delivers ranged notifies in pairs. When a state stops playing inside a range it began (an instant transition, an interrupted crossfade, or the end of its crossfade out), the machine fires the `EventEnd` right away with `Weight` 0, and an `EventEnd` reached below `SetEventWeightThreshold` still fires. It drops an `EventEnd` whose `EventBegin` it did not deliver, because the state started inside the range or entered it below the threshold.

`LoadEventsSidecar` requires the versioned `{"version": 2, "clips": {...}}` envelope (`EventsSidecarVersion`; version 1 files, which have no `duration`, still load) and refuses missing or unsupported versions, a negative `duration`, unknown or misspelled keys, duplicate keys, and trailing data with a located `*loaderr.Error`. `LoadEventsFromGLTFExtras` and `ClipFromGLTF` ignore absent, `null`, or non-object `extras` as well as unrelated `extras` keys, and return a `*loaderr.Error` naming `animations[i].extras...` when `events` or `nsgo_events` is present and malformed.

During a crossfade each state fires its events at its crossfade weight at the midpoint of the part of the step inside the crossfade, so the step that completes the crossfade still fires the outgoing state's events.

You can also pull fired events once per step with `sm.DrainEvents()` or drive standalone clips through `EventDispatcher`.

## Paired animations

Handshakes, hugs, takedowns, throws and lifts play two clips of one length together, with the second character standing at a fixed offset from the first. Mark each glTF animation of the pair with `extras.nsgo_pair`, next to its events:

```json
{"name": "handshake_a", "extras": {"nsgo_pair": {"role": "a", "partner": "handshake_b", "offset": {"translation": [0, 0, -1.2], "rotation": [0, 1, 0, 0]}}}}
```

`role` is `"a"` or `"b"`, `partner` names the other clip, and `offset` is B's root relative to A's root at frame 0: `translation` defaults to zero and `rotation`, a quaternion `[x, y, z, w]` normalized on load, to the identity. Write the offset on either clip or on both; two offsets must agree within 1e-4. `ClipFromGLTF` reads it into `Clip.Pair` and `LoadPairsFromGLTFExtras` reads a whole document; both refuse unknown or repeated keys, a missing role or partner, an array of the wrong length and a zero rotation with a located `*loaderr.Error`. `Retarget` keeps a clip's pairing, offset unchanged.

`Library.Pair`, given either clip's name, or `NewClipPair` checks that the clips name each other, take opposite roles and last equally long (within a millisecond), and a `PairPlayer` plays them:

```go
pair, err := clips.Pair("handshake_a")
if err != nil {
	return err
}
pp, err := anim3d.NewPairPlayer(pair)
if err != nil {
	return err
}
if err := pp.BindPlayers(heroPlayer, guardPlayer); err != nil {
	return err
}
pp.EventsB().OnEvent(func(ev anim3d.FiredEvent) { guardReact(ev.Event.Name) })
pp.Start(heroTransform)
guardTransform = pp.WorldB()
```

`Start` places B at A's transform times the offset and starts both clips on that step; `StartFrom(worldA, fromB, steps)` slides B there over `steps` updates instead. `Update(dt)` advances both clips on one clock, so `SetSpeed`, `Pause`, `Resume` and `Seek` keep them locked, and fires each clip's events once to its own dispatcher (`EventsA`, `EventsB`) on the step that crosses them, so contact events authored on one frame fire together. A ranged event fires `EventBegin` and `EventEnd` in pairs, as in a state machine: `Start` or `Seek` inside a range ends it at weight 0. Bound `Player`s are paused and seeked to the pair's time; without them, read `PoseA` and `PoseB`. The pair does not loop unless `SetLoop(true)`.

## Inverse kinematics and root motion

- **Two-bone IK** (legs/arms): `newMid, newEnd, rootRot, midRot := anim3d.SolveTwoBoneIK(hip, knee, ankle, footTarget, kneePole)` solves an exact analytic hinge bend oriented toward `pole`. If one bone has zero length, the other bone alone is aimed at the target.
- **FABRIK** (arbitrary chains such as spines, tails, or tentacles): `solved := anim3d.SolveFABRIK(jointPositions, target, 10, 0.001)`.
- **CCD** (cyclic coordinate descent over world-space points): `solved := anim3d.SolveCCD(jointPositions, target, 10, 0.001)`.
- **Spline IK** (tails, ropes, snakes and cables that follow a curve): `fitted := anim3d.SolveSplineIK(jointPositions, curve, distance)` places the root at arc length `distance` on `curve`, any `anim3d.SplineIKCurve` (`Length`, `PointAtDistance`, `TangentAtDistance`, `Closed`, which every `math3d.Curve3D` has), and each next joint on the curve further along, at the first point whose straight-line distance from the previous joint is that bone's rest length, as Blender's Spline IK does, so bone lengths never change. Before the start or past the end of an open curve the chain continues straight along the tangent there; a closed curve wraps, and a bone longer than a closed curve allows is kept at its length, pointing at the farthest point of the loop. It returns positions only; turning the joints is up to the caller, as the cutscene `splineik` track does. A nil or zero-length curve, a non-finite distance or fewer than two joints return a copy of the input.
- **Root motion**: extract per-step translation and yaw/rotation deltas from an authored clip, strip root movement from the sampled pose so the mesh does not double-move, and apply it to the character's world transform:

```go
opts := anim3d.RootMotionOptions{RootJoint: 0, ExtractYawOnly: true, StripRootXZ: true, StripRootRot: true}
rm := anim3d.ExtractRootMotion(attackClip, prevTime, currTime, opts)
pose = anim3d.StripRootMotion(pose, opts)
characterTransform = anim3d.ApplyRootMotion(characterTransform, rm)
```

For vaults, mantles, climbs and lunges whose obstacles vary, `WarpRootMotion` replaces `ApplyRootMotion` and bends the root motion inside a `MotionWarp` window so the character reaches `Target` exactly at the window's end, as Unreal's Motion Warping and Unity's `MatchTarget` do. `Components` selects `WarpHorizontal` (X and Z), `WarpVertical` (Y) and `WarpYaw`; each step takes the share of the remaining correction that its authored motion is of the motion left in the window, so the clip keeps its timing, and everything outside the window or not selected moves exactly as authored. Only forward playback through the window is warped; the reverse half of a `LoopPingPong` cycle moves as authored:

```go
start, end := vaultWindow.Span() // a ranged ClipEvent
warp := anim3d.MotionWarp{Start: start, End: end, Target: ledgeTransform, Components: anim3d.WarpAll}
characterTransform = anim3d.WarpRootMotion(vaultClip, prevTime, currTime, characterTransform, warp, opts)
```

A step that crosses the end of a looping clip, whether passed as wrapped times (`currTime < prevTime`) or monotonic ones, is split at each loop boundary and its rotations compose in playback order, so one long step turns the character exactly as the shorter steps on either side of the boundary would, including clips that pitch and yaw at once. `DeltaPos` is measured in the clip's root parent space and the pieces add.

`anim3d.BoneMap` stores a versioned mapping beside a model from the roles of a bone profile to the model's bones: the built-in `humanoid` or `quadruped` profile (`BuiltinBoneProfile`), or a custom one the map lists as roles with their parents. Its `Chains` name extra chains such as a tail, wings or ears from base to tip. `GuessBoneMap` proposes mappings from common names, such as Mixamo's `mixamorig:LeftHand` and `mixamorig:LeftUpLeg`, game-style `pelvis`, `thigh_l` and `forearm_r`, or side-suffixed `hand_l` and `Hand.R`, never maps a role to a bone on the other side, prefers a bone named exactly as the role, and reports the roles it could not map for review; `GuessProfileBoneMap` does the same for any profile and also gathers its chains (`tail_01`, `tail_02` for the quadruped's `Tail`). Maps round-trip through strict YAML.

`anim3d.Retarget(clip, srcRig, dstRig, srcMap, dstMap, opts)` plays a clip authored on one rig on another through their two bone maps of one profile, so one clip pack (a Mixamo download, an animation-only GLB) drives characters whose bone names, order, rest pose and proportions differ. Each mapped bone turns from its rest orientation by the same model-space rotation as its source bone, after its rest is turned to point where the source bone points at rest, so a T-pose clip plays as a T-pose on an A-pose rig; root motion follows the profile's first role (Hips in the built-in profiles, the first listed role in a custom one), its translation scaled by the ratio of the rigs' rest heights of that role, which needs no feet, so both rigs are taken to stand on Y = 0. A chain both maps name transfers whatever its bone counts: each destination bone takes the source chain's rotation at the same share of the chain's rest length, so a three-bone tail drives a five-bone one, and a one-bone chain such as a clavicle aims along its bone toward its farthest child bone, so it lifts to where the source's does even when the two rest at different angles. Only roles and chains both maps name are transferred, bones without either keep their rest transform, and a map naming a bone its rig lacks fails with `ErrRetarget` and `ErrSourceBoneMap` or `ErrTargetBoneMap`. The root role is optional: without it in both maps, an upper-body rig or a prop with an arm chain still takes the other roles, and `RetargetWithReport` returns a `RetargetReport` saying root motion was skipped, besides the roles and chains transferred and the root scale. `RetargetOptions.FrameRate` resamples at a fixed rate instead of the source keyframe times, and `RetargetOptions.Sampler` poses the source through a `RetargetSampler` (`RetargetSamplerFunc` adapts a function), such as a non-looping `Player` seeked to each time, so STEP and CUBICSPLINE clips retarget at their exact values rather than as linear keys. For a model assembled from several skinned meshes, such as a body and garments bound to the same joints, `NewRigAllSkins(doc)` builds one rig over every skin's joints and refuses two skins that give one bone name to different nodes with `ErrSkinBoneConflict`.

`anim3d.Library` gathers named clips from any number of glTF files (`AddGLTF`, `Add`) and resolves them by name (`Clip`), for a `StateMachine` state or `BuildGraphWithLibrary`, where an animgraph clip name the model has no animation for resolves in the library. `Library.Retarget` converts a whole pack for another rig:

```go
var pack anim3d.Library
if err := pack.AddGLTF(locomotionDoc); err != nil {
	return err
}
clips, err := pack.Retarget(packRig, heroRig, &packMap, &heroMap, anim3d.RetargetOptions{})
if err != nil {
	return err
}
graph, err := anim3d.BuildGraphWithLibrary(ag, heroDoc, clips)
```

### Loading BVH motion-capture files

`anim3d.LoadBVH(r)` and `anim3d.LoadBVHFS(fsys, path)` (plus `LoadBVHWithOptions` / `LoadBVHFSWithOptions` with `BVHOptions{Scale, ClipName}`) parse Biovision Hierarchy (`.bvh`) captures directly into a `*Rig` and `*Clip` without Blender conversion:

```go
bvhRig, bvhClip, err := anim3d.LoadBVHFSWithOptions(fsys, "mocap/walk.bvh", anim3d.BVHOptions{Scale: 0.01})
if err != nil {
	return err
}
bvhMap, _ := anim3d.GuessBoneMap(bvhRig.BoneNames())
heroClip, err := anim3d.Retarget(bvhClip, bvhRig, heroRig, &bvhMap, &heroMap, anim3d.RetargetOptions{})
```

Each `ROOT` and `JOINT` becomes a `Rig` bone with its `OFFSET` rest transform (multiplied by `Scale`, default `1`), while `End Site` tips are validated and omitted. When a `ROOT` has `OFFSET.Y == 0` and its rest descendants (including `End Site`s) extend below `Y = 0` — the standard CMU, Mixamo, and Blender BVH convention where `MOTION` stores floor-space hip height — `LoadBVH` grounds that root's rest height onto `Y = 0` (`RestTransform(root).Pos.Y = -minY`) while still adding `MOTION` position channels to the file's raw `OFFSET`, so `Retarget` derives the true standing `RootScale` and keeps feet grounded. Arbitrary `CHANNELS` orders (`ZXY`, `ZYX`, `XYZ`, `YXZ`, `YZX`, `XZY`, partial channels, and 6-channel non-root joints) compose intrinsic degree rotations in exact listed order into shortest-arc hemisphere-continuous `math3d.Quat` keyframes. `LoadBVHFS` defaults `Clip.Name` to the file's base name without its extension so clips plug straight into `Library`, `StateMachine`, and `Retarget`. Malformed, truncated, or out-of-bounds inputs return `*loaderr.Error` values wrapping `ErrBVH`.

### Spring bones

Simulate secondary motion for hair, tails, ears, capes, and soft accessories after animation and IK using deterministic, zero-allocation fixed-step Verlet integration (`anim3d.NewSpringBones`) or directly from a glTF/VRM model's `VRMC_springBone` 1.0 extension (`anim3d.SpringBonesFromGLTF`):

```go
rig, err := anim3d.NewRig(doc, 0)
if err != nil {
	return err
}
springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
	Root: "Hair1", Tip: "Hair5",
	Stiffness: 0.8, Drag: 0.4, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
})
springs.AddCollider(anim3d.SphereCollider{Bone: "Head", Offset: math3d.Vec3{Y: 0.08}, Radius: 0.11})
springs.SetWind(math3d.Vec3{X: 0.5})

// After animation and IK:
pose = springs.Apply(pose, modelWorld, dtSec)
springs.Reset() // clear accumulated velocity on teleport
```

- **Per-joint tuning and hinge constraints**: configure chain-wide defaults (`Stiffness`, `Drag`, `Gravity`, `Radius`, `RotationAxis`) or override individual joints via `SpringChain.Joints` (or supply an explicit ordered `Joints` slice). Setting `RotationAxis` constrains a joint to hinge strictly around that local axis; setting `Center` simulates the chain in that bone's space instead of world space.
- **Colliders and groups**: attach `SphereCollider`, `CapsuleCollider`, or `PlaneCollider` to named bones via `AddCollider` or `AddColliderGroup`. Colliders with an empty `Group` collide with all chains; named groups collide only with chains listing that group in `ColliderGroups`. `SphereCollider.Inside` and `CapsuleCollider.Inside` keep joints inside the volume (matching `VRMC_springBone_extended_collider`).
- **`VRMC_springBone` loading**: `anim3d.SpringBonesFromGLTF(doc)` reads glTF `VRMC_springBone` (`specVersion: "1.0"`) springs, joints, center nodes, colliders (including `VRMC_springBone_extended_collider` plane and inside volumes), and collider groups directly with no conversion step. Unsupported extension versions (including legacy VRM 0.x) are refused with a clear error.
- **Modifier stack and zero per-step allocations**: `springs.Modifier()` adapts `*SpringBones` into a `ModifierStack` entry (supporting `SetInfluence` and `ModifierStack.Reset`). All scratch pose, forward kinematics, collider, and segment buffers are preallocated so `Apply` and `ModifierStack.ApplyStep` perform zero heap allocations per step.

For scene-object chains authored in a cutscene, use the `kind: spring` track documented in [Spring tracks (3D)](cutscene.md#spring-tracks-3d). It shares these stiffness, drag, gravity, wind, and collider concepts; glTF skin modifiers remain a separate path.

### VRM 1.0 humanoid mapping, expressions, and look-at

For `.vrm` / glTF documents carrying `VRMC_vrm` (`specVersion: "1.0"`), `anim3d` provides headless avatar helpers with no GPU dependency:

- **Humanoid retargeting (`BoneMapFromVRM`, `VRMHumanBoneNode`)**: builds a `ProfileHumanoid` `BoneMap` directly from `doc.VRM.Humanoid.HumanBones` (falling back from `upperChest` to `Chest` when `chest` is omitted) so any BVH or glTF clip plugs straight into `anim3d.Retarget` and `anim3d.Library`.
- **Expressions (`NewVRMExpressionState`)**: tracks preset and custom expression weights (`SetWeight`, `Weight`, `Reset`) and evaluates VRM 1.0 `IsBinary` thresholding (`>= 0.5 -> 1`), `overrideBlink` / `overrideLookAt` / `overrideMouth` (`block` and `blend` suppression), additive morph-target weights, material color binds, and texture transform binds into a `VRMExpressionResult`.
- **Look-at (`NewVRMLookAtEvaluator`)**: converts a world-space target relative to the head bone's `OffsetFromHeadBone` into head-local yaw and pitch, evaluates VRM 1.0's asymmetric inner/outer horizontal and up/down vertical range curves, and outputs either left/right eye bone delta quaternions (`type: "bone"`) or `lookLeft`/`lookRight`/`lookUp`/`lookDown` expression weights (`type: "expression"`), scaled by `VRMExpressionResult.LookAtOverrideScale`.

### Modifier stacks

Build a `Rig` from a loaded `*gltf.Document` (`anim3d.NewRig(doc, skinIndex)`, or `anim3d.NewRigAllSkins(doc)` for every skin's joints) or an explicit bone hierarchy (`anim3d.NewRigFromBones(bones)`), then stack post-animation pose corrections addressed by bone name with `anim3d.NewModifierStack(rig, modifiers...)`:

```go
rig, err := anim3d.NewRig(doc, 0)
if err != nil {
	return err
}
stack := anim3d.NewModifierStack(rig,
	&anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 8},
	&anim3d.TwoBoneIK{Root: "UpperLeg.L", Mid: "LowerLeg.L", Tip: "Foot.L", PoleBone: "Knee.L"},
	&anim3d.ChainIK{
		Root:   "Spine",
		Tip:    "Hand.R",
		Solver: anim3d.CCD,
		Limits: []anim3d.JointLimit{{Bone: "Forearm.R", MinAngle: 0, MaxAngle: 2.6}},
	},
	&anim3d.FootPlacement{
		Foot: "Foot.R",
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return groundHit(from, to)
		},
	},
)
stack.SetTarget("Head", targetWorld)
stack.SetInfluence(1, 0.5)
pose = stack.Apply(pose, modelWorld) // or stack.ApplyStep(pose, modelWorld, dtSec)
```

- **Ordered, deterministic, zero allocations per step**: `ModifierStack` preallocates its output pose, blend snapshot, forward kinematics matrices, and per-modifier solver buffers at construction so `Apply` / `ApplyStep` allocate nothing per frame. The returned `Pose` aliases a stack-owned slice valid until the next `Apply` call (call `pose.Clone()` to keep a snapshot) and leaves the input pose unchanged.
- **Per-modifier influence (`SetInfluence`)**: influence `0` skips the modifier and returns the pose before it unchanged, `1` applies its full correction, and values in between blend each joint linearly for translation and scale and by shortest-path slerp for rotation.
- **Built-in modifiers (preserving bone twist)**:
  - `LookAt`: aims `Bone`'s local `Forward` axis at the world-space target set via `SetTarget`, clamping yaw and pitch to `MaxYaw` and `MaxPitch` without introducing roll, with optional exponential smoothing (`Smooth`) and `Reset` for teleports.
  - `TwoBoneIK`: runs `SolveTwoBoneIK` on `Root -> Mid -> Tip` (steered by `PoleBone` or `SetPoleTarget`) and converts the world-space delta rotations back to local rotations preserving bone twist.
  - `ChainIK`: solves arbitrary ancestor-to-descendant chains (`Root .. Tip`) using `FABRIK` (default) or `CCD`, enforcing `JointLimit`s (cone angle from rest when `Axis` is zero, or pure hinge around `Axis` when set) relative to rest pose.
  - `FootPlacement`: casts world-space rays via a caller-supplied `Ray` callback (independent of `physics3d`), shifts the pelvis (`Pelvis`, or inferred from the leg root) to handle stairs and slopes, runs two-bone leg IK onto the hit points, and aligns each foot to the ground normal clamped by `MaxFootTilt`.
  - Custom modifiers implement `Modifier` or wrap a callback with `PoseModifierFunc`.

## Animation graph files (`*.animgraph.yaml`)

Define multi-layer 3D animation graphs as versioned YAML (`type: animgraph`, `version: 1`, `resource.AnimGraph`) and instantiate them against a loaded `*gltf.Document` with `anim3d.LoadGraph` (or `ParseGraph` / `BuildGraph`):

```yaml
type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
```

```go
g, err := anim3d.LoadGraph(lib, "anims/hero.animgraph.yaml", doc)
if err != nil {
	return err
}
g.SetFloat("speed", moveSpeed) // or g.SetFloat("parameters/locomotion/blend_position", moveSpeed)
g.SetBool("airborne", isAirborne)
g.Trigger("attack")
pose := g.Update(dt)
g.Travel("jump")
_ = pose
```

- **Strict validation with file and line**: unknown fields, unknown glTF animation names, unknown or non-skin bone names in masks, invalid condition expressions, and undeclared or mistyped parameters are refused with a `*loaderr.Error` pointing at the file, line, column, and field path. `game check` (`pkg/tooling/assetcheck`) runs the same checks on every `*.animgraph.yaml` file in a project against its referenced `model`.
- **Conditions and parameters**: transition `when` expressions are compiled with `animclip.CompileCondition` against the declared `float`, `bool`, and `trigger` parameters. Parameters can be addressed by declared name (`speed`, `attack`) or by path (`parameters/speed`, `parameters/<state>/blend_position`, `parameters/<state>/blend_position.x`, `parameters/<state>/blend_position.y`, `parameters/<node>/time_scale`, `parameters/<node>/time_seek`, `parameters/<layer>/weight`, `parameters/<layer>/add_amount`, `parameters/<layer>/blend_amount`, `parameters/<layer>/fire`).
- **Exit time**: a transition's `exitTime` (`Transition.ExitTime` in Go) holds it back until the source state has played that fraction of its clip or blend cycle since it was entered, so `attack` to `locomotion` at `exitTime: 0.9` returns with no parameter change, `exitTime: 1` on a non-looping state waits for its clip to finish, and `2.5` waits for half of the third loop. With `when` also set both must hold, which makes combo windows: `attack1` to `attack2` at `exitTime: 0.6` with `when: attack` follows the trigger only from 60% on. `StateMachine.NormalizedTime` reports the value it is compared with. A transition with neither `when` nor `exitTime` is only followed by `Travel`.
- **Named bone masks**: `mask.branch` resolves a bone name through the glTF skin (or node hierarchy when the document has no skins) and weights that joint and all descendants; `mask.bones` applies per-bone weight overrides by bone name.
- **Layer sources and modifiers**: layers accept `machine` (with `clip`, `blend1d`, and `blend2d` states, `speed`, `loop`, `timeScale`, `timeSeek`, and `*` wildcard transitions), `oneShot`, `clip`, `blend1d`, `blend2d`, `blend` (two-clip blend by `weight` or float `param`), and `add` (additive clip by name, optionally relative to a reference clip `ref` sampled at time 0, scaled by `amount` or float `param`). State clips, blend spaces, `clip`, `add`, and `blend` default to looping unless `loop: false` is set; `oneShot` always plays once and fades back out automatically.
- **Standalone nodes and `Travel`**: the same runtime nodes are available directly in Go as `OneShot` (fades in over `FadeIn`, fades out over `FadeOut`, and auto-returns to `Base` or zero weight inside a `LayerStack`), `TimeScale` (`Scale: 0` pauses), `TimeSeek`, `AddNode`, and `BlendNode`, and `StateMachine.Travel` (and `Graph.Travel` / `Graph.TravelLayer`) follows the shortest path of registered transitions hop by hop across each transition's crossfade while pausing conflicting automatic transitions until arrival.
- **Optional `modifiers` section**: declare post-animation `lookAt`, `twoBoneIK`, `chainIK` (`solver: fabrik` or `ccd`, with `limits`), `footPlacement`, and `springBones` (authored `chains` / `colliders` / `wind` and/or `fromGLTF: true` to import `VRMC_springBone`) modifiers by bone name under top-level `modifiers:`. Each modifier supports fixed `influence` or a float `influenceParam`. `LoadGraph` / `ParseGraph` (and `game check`) validate every modifier bone name and chain hierarchy with file-and-line errors; at runtime set targets with `g.SetModifierTarget`, attach foot rays with `g.SetFootPlacementRay`, update spring wind with `g.SetSpringWind`, and run `pose = g.ApplyModifiers(pose, modelWorld, dt)`.
