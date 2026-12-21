---
title: skeletal
description: Pose, skin, animate and crossfade 2D bone rigs.
group: 2D Games
order: 40
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/skeletal"
```

2D skeletal rigs, forward kinematics, skins, keyframe animation and crossfade blending, drawn into a `core.Drawing` through `sprite.Batch`.

## Format decision

`skeletal` defines an open, versioned YAML format (`.skel.yaml`, version `1`), read by `Load` and written by `Encode` with `go.yaml.in/yaml/v3`:

- **No proprietary runtime license**: The schema is open, so a game that reads it needs no paid runtime license and stays under MIT.
- **Text for review**: Like every file a game's author edits in this repository, a rig is plain YAML with one bone, slot, attachment or keyframe per line, so a person or an AI can edit it by hand and a diff shows exactly what moved.
- **No extra dependencies**: The YAML library is the one `sceneformat` and the data tables already use; there is no binary decoder or code generation.
- **Native screen coordinates**: Uses the same coordinate system as `sprite` and `core.Drawing` (`+X` right, `+Y` down, rotations in radians clockwise on the screen), so rig data and runtime transforms match without axis flips or unit conversion.
- **Simple to export**: The flat layout (bones, slots, skins, animations) makes writing a short exporter from DragonBones, Blender or custom tools — or authoring rigs by hand — straightforward.
- **Strict and versioned**: Every file carries `version: 1`; `Load` rejects missing or unsupported versions, unknown fields, duplicate keys, trailing documents and non-finite numbers (`.nan`, `.inf`).
- **JSON still loads**: A version-1 rig written as JSON, as earlier releases read it, loads too when the JSON is also valid YAML: keys spelled exactly as the schema spells them (matching is case-sensitive) and no `\/` escape, which YAML does not have. `Encode` writes it back as YAML.

## Coordinates and units

- **Position (`x`, `y`, `originX`, `originY`)**: points in NSGo's 2D drawing space (`+X` right, `+Y` down).
- **Rotation (`rotation`, `angle`)**: radians, clockwise on the screen.
- **Scale (`scaleX`, `scaleY`)**: multipliers about the bone or attachment origin, defaulting to `1` when omitted.
- **Time (`duration`, `time`)**: seconds as YAML numbers in `[0, MaxSeconds]` (one million seconds), converted to `time.Duration` to the nearest nanosecond on load.

## YAML schema (version 1)

| Field | Type | Description |
| --- | --- | --- |
| `version` | `int` (required) | Schema version. Must be `1`. |
| `name` | `string` | Optional rig name. |
| `bones` | `[]Bone` | Bone hierarchy in bind pose. Parents may appear in any order; cycles and unknown parents are rejected. |
| `slots` | `[]Slot` | Draw-ordered slots, back to front. Each binds to a bone. |
| `skins` | `map[string]map[string]Attachment` | Maps skin name (default `"default"`) to a map of slot name to attachment. |
| `animations` | `map[string]Animation` | Maps animation name to its bone and slot timelines. |
| `constraints` | `[]Constraint` | Optional post-animation IK, aim, transform, path and spring constraints evaluated in declaration order. |

### Bone

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `name` | `string` (required) | — | Unique bone name. |
| `parent` | `string` | `""` | Parent bone name, or empty for a root bone. |
| `x`, `y` | `float32` | `0` | Local bind-pose offset in the parent's space. |
| `rotation` | `float32` | `0` | Local bind-pose rotation in radians, clockwise. |
| `scaleX`, `scaleY` | `float32` | `1` | Local bind-pose scale. |
| `length` | `float32` | `0` | Optional bone length for editors and debug views. |

### Slot

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `name` | `string` (required) | — | Unique slot name. |
| `bone` | `string` (required) | — | Name of the bone whose world transform the slot follows. |
| `attachment` | `string` | `""` | Optional default atlas frame name when no skin supplies one. |
| `alpha` | `float32` | `1` | Bind-pose slot opacity in `[0, 1]`. |
| `color` | `string` | `""` (white) | Optional bind-pose slot tint as `"#rrggbb"` or `"#rrggbbaa"`. |
| `blend` | `string` | `"normal"` | Optional slot composite mode: `"normal"`, `"additive"`, `"multiply"`, or `"screen"`. |

### Attachment (inside `skins[skin][slot]`)

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `frame` | `string` | `""` | Atlas frame name in `sprite.Atlas.Frames`; empty hides the slot. |
| `x`, `y` | `float32` | `0` | Local offset from the slot's bone. |
| `rotation` | `float32` | `0` | Local rotation in radians, clockwise. |
| `scaleX`, `scaleY` | `float32` | `1` | Local scale. |
| `originX`, `originY` | `float32` | `0` | Pivot point in the untrimmed atlas frame (matches `sprite.Sprite`). |
| `mesh` | `Mesh` | — | Optional weighted triangle mesh rendered with `DrawVertices`; its `frame` selects the atlas texture. |
| `clipping` | `Clipping` | — | Optional rigid or bone-weighted polygon clipping mask (`{endSlot, vertices, weights}`); mutually exclusive with `mesh`. |

A `mesh` attachment holds normalized `uvs`, bind-pose `vertices` in attachment space, zero-based `triangles` indices in triples, and one to four `{bone, w}` `weights` per vertex whose weights sum to `1` (within `±0.001`). `Skeleton.Draw` applies linear blend skinning from bind-pose inverse bone transforms plus any active `deform` offsets on the CPU into reused vertex buffers, remaps normalized UVs through the atlas frame's rectangle (accounting for trimmed frames' `OffsetX`, `OffsetY`, `Width`, and `Height` while clamping inside the packed frame), and submits triangles through `core.Drawing.DrawVertices` in exact slot draw order.

A `clipping` attachment holds bind-pose `vertices` (flat `x/y` pairs), optional per-vertex `weights` (one to four `{bone, w}` entries summing to `1`; omit for a rigid polygon), and optional `endSlot`. During `Draw`, an active clipping polygon with at least three vertices pushes a `core.Drawing` clip path that masks subsequent slots through `endSlot` (or through the end of draw order when `endSlot` is omitted) and pops cleanly before any later clipping attachment starts. Clipping attachments are non-hittable masks and also clip `HitTest` for the slots they cover.

When the active skin does not define an entry for a slot, the skeleton falls back to the `"default"` skin. Setting `frame: ""` explicitly hides a rigid slot in that skin.

### Animation

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `duration` | `float64` | last keyframe | Duration in seconds. Derived from the latest keyframe when omitted. |
| `loop` | `bool` | `false` | File-level default looping preference. |
| `bones` | `map[string]BoneTimeline` | — | Per-bone `translate`, `rotate`, and `scale` tracks. |
| `slots` | `map[string]SlotTimeline` | — | Per-slot `attachment`, `alpha`, `color`, and `deform` tracks. |
| `drawOrder` | `[]DrawOrderKeyframe` | — | Step-interpolated `{time, offsets: [{slot, offset}]}` slot draw-order reorderings. |
| `events` | `[]Event` | — | `{time, name}` markers in increasing time order, each within `[0, duration]` with a non-empty `name`, plus optional `int` (32-bit integer), `float` (finite) and `string` payloads. |

Bone timelines apply relative to the bone's bind pose: `translate` (`x`, `y`) and `rotate` (`angle`) add to the bind pose, while `scale` (`x`, `y`, each defaulting to `1`) multiplies it. Rotation tracks interpolate along the shortest arc across `±π`.

Slot `attachment` keyframes (`{time, frame}`) step immediately to `frame` at `time` (empty hides the slot). Slot `alpha` keyframes (`{time, value}`) interpolate opacity in `[0, 1]`. Slot `color` keyframes (`{time, color, curve, bezier}`) interpolate `"#rrggbb"` / `"#rrggbbaa"` tints across both rigid sprites and weighted meshes (combining with `Skeleton.Tint`, `Skeleton.Alpha`, and `SlotData.Alpha` without double-multiplying alpha). Slot `deform` keyframes (`{time, offsets, curve, bezier}`) interpolate per-vertex attachment-space x/y deltas for a mesh slot; empty `offsets: []` means zero deformation, and non-empty `offsets` must match the vertex count (`2 * vertices`) of every mesh the slot has in any skin, so a slot whose meshes differ in vertex count between skins cannot carry non-empty deform keys. Animation `drawOrder` keyframes step immediately to the reordered slot list (empty `offsets: []` restores bind order), updating both `Draw` and front-to-back `HitTest`.

Every continuous keyframe accepts an optional easing curve applied to the segment starting at that keyframe:

- `"linear"` (default): constant speed to the next keyframe.
- `"stepped"`: holds the keyframe's value until the next keyframe's time.
- `"bezier"`: cubic Bezier easing with `bezier: [cx1, cy1, cx2, cy2]`, where `cx1` and `cx2` lie in `[0, 1]` (`cy1` and `cy2` may overshoot). Control points on any other curve are rejected.

### Constraints (optional `constraints` list)

Post-animation constraints run in declaration order after animation sampling and before skin matrix computation, so weighted meshes deform with the constrained pose. Each entry carries `name` (unique), `kind`, optional `mix` in `[0, 1]` (default `1`), and the matching configuration block:

| `kind` | Block | Key fields |
| --- | --- | --- |
| `"two_bone_ik"` | `twoBoneIK` | `root`, `mid`, optional `tip` (or `mid.length > 0`), optional `targetBone`, `bend` (`"clockwise"` / `"counterclockwise"`), `stretch`, `maxStretch`, `softness`. |
| `"chain_ik"` | `chainIK` | `root`, `tip`, optional `targetBone`, `solver` (`"fabrik"` / `"ccd"`), `iterations` (default `10`), `tolerance` (default `0.0001`), optional `limits: [{bone, minAngle, maxAngle}]`. |
| `"aim"` | `aim` | `bone`, optional `targetBone`, local `axisX`/`axisY` (default `(1, 0)`), optional `minAngle`/`maxAngle` relative to bind pose. |
| `"transform"` | `transform` | `bone`, optional `targetBone`, `offsetX`/`offsetY`/`offsetRotation`/`offsetScaleX`/`offsetScaleY`, `translateMix`/`rotateMix`/`scaleMix` (default `1`). |
| `"path"` | `path` | `bones`, optional `points` (flat x/y pairs), `closed`, `smooth` (Catmull-Rom vs polyline), `worldSpace`, `position`, `spacing`, `offsetRotation`, `translateMix`/`rotateMix` (default `1`). |
| `"spring"` | `spring` | `bone`, `axisX`/`axisY`, `length`, `stiffness` (default `120`), `damping` (default `10`), `gravityX`/`gravityY`, `inertia` (default `1`), optional `minAngle`/`maxAngle`. |

### Sample rig

A complete 7-bone character with two skins (`"default"` and `"armored"`) and three animations (`"walk"`, `"run"`, `"jump"`) lives in [runner.skel.yaml](../../../pkg/skeletal/testdata/runner.skel.yaml). A minimal excerpt:

```yaml
version: 1
name: runner
bones:
  - {name: root}
  - {name: torso, parent: root, y: -18, length: 16}
  - {name: head, parent: torso, y: -16, length: 12}
slots:
  - {name: torso, bone: torso}
  - {name: head, bone: head}
skins:
  armored:
    head: {frame: helmet, originX: 6, originY: 12}
    torso: {frame: torso_armor, originX: 6, originY: 16}
  default:
    head: {frame: head, originX: 6, originY: 12}
    torso: {frame: torso, originX: 6, originY: 16}
animations:
  walk:
    duration: 0.8
    loop: true
    bones:
      torso:
        translate:
          - {time: 0, x: 0, y: 0, curve: bezier, bezier: [0.25, 0.1, 0.25, 1]}
          - {time: 0.2, x: 0, y: -2}
          - {time: 0.4, x: 0, y: 0}
```

### Canonical form

`Encode` writes one canonical form, so saving a rig never produces a diff by itself:

- Keys follow the schema order above; skins, attachments, animations and timelines are sorted by name in plain byte order, as `sort.Strings` sorts them (`B` before `a`, `a10` before `a2`); bones and slots keep their order.
- Every bone, slot, attachment and keyframe is one flow mapping on its own line.
- Fields equal to their defaults are left out, except that a keyframe always writes its `time` and values and an animation always writes its `duration`.
- Numbers use the shortest digits that read back to the same value, in plain decimal notation without an exponent (`1000000`, `0.0000001`), so YAML 1.1 readers such as PyYAML read them as numbers; times read back to the same nanosecond.
- Comments, anchors and other formatting are not kept.

Loading a file already in this form and encoding it gives the same bytes back, and loading what `Encode` wrote gives the same rig. `Encode` refuses, with the same errors as `Load`, any rig `Load` would refuse.

## Runtime API

### Loading and setup

- `Load(data []byte) (*SkeletonData, error)` parses and validates the rig, rejecting cycles, missing parents, duplicate names, unknown targets and invalid curves. One `*SkeletonData` can be shared across any number of live skeletons.
- `Encode(sd *SkeletonData) ([]byte, error)` writes the rig as a canonical `.skel.yaml` document, for editors and exporters that save rigs.
- `NewSkeleton(data *SkeletonData, atlas *sprite.Atlas) *Skeleton` creates a live skeleton at scale `(1, 1)` and alpha `1` in its bind pose, activating `"default"` if defined.

### Root transform, skins and attachments

- Root fields `X`, `Y`, `Rotation`, `ScaleX`, `ScaleY`, `FlipX`, `FlipY`, `Alpha` and `Z` position, orient, mirror and fade the whole rig.
- `SetSkin(name string) error` switches the active skin (falling back to `"default"` for slots not overridden by `name`).
- `SetAttachment(slot, frame string)` overrides a slot's atlas frame (empty hides it); `ClearAttachment(slot string)` removes the override.
- `UpdateWorldTransforms()` runs forward kinematics down the bone tree; `WorldBone(name string) (BoneTransform, bool)` reads any bone's world position, rotation and scale for attaching weapons, hitboxes or particles.
- `Draw(d *core.Drawing)` updates world transforms and draws every visible slot in slot draw order, batching consecutive rigid slots through `sprite.Batch` and consecutive weighted mesh attachments through `core.Drawing.DrawVertices`.
- `Bounds() math2d.Rect` returns the axis-aligned bounding box covering all visible slots using deformed world-space vertices for mesh attachments and transformed frame rectangles for rigid attachments.
- `HitTest(x, y float32) (string, bool)` tests drawing point `(x, y)` front-to-back across visible slots using deformed triangles for mesh attachments and transformed rectangles for rigid attachments, returning the hit slot's name.
- `DeformedMesh(slot string, dst []float32) ([]float32, []uint16, bool)` writes the current world-space deformed vertices of `slot`'s mesh attachment into `dst` (reusing its backing array) and returns the vertices and triangle indices.

### Animation, multi-track mixing, and crossfade blending

- `Play(anim string, loop bool) error`, `Crossfade(anim string, duration time.Duration, loop bool) error`, and `Stop()` operate on track `0` for full single-track compatibility.
- `SetTrack(track int, anim string, cfg TrackConfig) error`, `CrossfadeTrack(track int, anim string, duration time.Duration, cfg TrackConfig) error`, and `ClearTrack(track int)` layer up to `MaxTracks` (`32`) independent animation tracks evaluated in ascending track-index order (`0, 1, 2, ...`) before `ModifierStack`.
- `TrackConfig` configures `Loop`, `Weight` in `[0, 1]` (`0` defaults to `1`), `BlendMode` (`BlendReplace` interpolating from the accumulated pose toward the track pose, or `BlendAdditive` adding `(trackPose - bindPose) * Weight`), `TimeScale` (`0` defaults to `1`; negative plays in reverse), `BoneMask`, and `SlotMask`. Masked-out bones and unkeyed channels keep lower tracks' poses intact; animation `DrawOrder` timelines reorder all slots regardless of `BoneMask` or `SlotMask`.
- `SetTrackWeight(track int, weight float32) error` (allows `0` to mute) and `SetTrackTimeScale(track int, scale float32) error` (allows `0` to pause or negative to reverse) adjust active tracks at runtime.
- `Update(dt time.Duration)` advances all active tracks and crossfades deterministically, fires `OnEvent` and `OnEventData` in ascending track order, mixes all tracks with zero per-frame allocations, and refreshes world transforms and constraints.
- `Animation() string`, `Done() bool`, `Blending() bool` query track `0`; `TrackAnimation(track)`, `TrackDone(track)`, `TrackBlending(track)`, and `TrackWeight(track)` query any numbered track.

### Post-animation IK, constraints and spring motion

- `Modifiers() *ModifierStack` and `SetModifiers(stack *ModifierStack)` inspect or replace the post-animation modifier stack (`NewSkeleton` populates it automatically from `SkeletonData.Constraints`). Built-in modifiers are `*TwoBoneIK`, `*ChainIK` (`FABRIK` / `CCD`), `*AimConstraint`, `*TransformConstraint`, `*PathConstraint` (accepting any `tween.Curve` or YAML points), `*SpringBone`, and custom `ModifierFunc`.
- `SetConstraintTarget(name string, x, y float32) error`, `ClearConstraintTarget(name string)`, `SetConstraintMix(name string, weight float32) error`, and `SetConstraintCurve(name string, curve tween.Curve) error` drive named constraints at runtime and validate names and finite/range bounds (for `PathConstraint`, `SetConstraintTarget` uses `x` as the starting arc-length `Position` and ignores `y`).
- `LocalBone(name string) (BoneTransform, bool)` and `SetLocalBone(name string, tr BoneTransform) error` read or override a bone's pre-constraint local transform.
- `SpringBone` advances with deterministic fixed-step implicit Euler substeps during `Update(dt)`, stays invariant across repeated `UpdateWorldTransforms()` / `Draw()` calls, and resets cleanly on `ResetToBindPose()`.

```go
data, err := skeletal.Load(runnerYAML) // the bytes of runner.skel.yaml
if err != nil {
	return err
}
hero := skeletal.NewSkeleton(data, atlas)
hero.X, hero.Y = 200, 300
_ = hero.Play("walk", true)

loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		if sprinting && hero.Animation() != "run" {
			_ = hero.Crossfade("run", 200*time.Millisecond, true)
		}
		hero.Update(dt)
		if hand, ok := hero.WorldBone("arm_r"); ok {
			emitSpark(hand.X, hand.Y)
		}
	},
}
// In a core.Canvas's Draw:
hero.Draw(d)
```

## Editing and placing rigs in scenes

`.skel.yaml` rigs can be authored visually in `game/editor` (bone handles, slot attachment origin handles, live deformed mesh wireframes, skin switching, timeline keying, and runtime playback/crossfade preview) and placed in `.scene.yaml` files via the built-in `skeletal` component (`sceneformat.SkeletalComponent`, fields `version`, `rig`, `atlas`, `skin`, `animation`, `loop`). See [2D skeletal rig editor](editor.md#2d-skeletal-rig-editor-886).

For standalone CPU skinning outside a `Skeleton`, `MeshAttachment`, `DeformMeshChecked`, `DeformMesh`, and the zero-allocation `DeformMeshInto` validate mesh data, weights, and deform offsets and compute deformed vertex positions directly from a map of `BoneTransform` values.

Captures rendered with `gametest.RenderOps` of the same cape rig before and after weighted mesh attachments and deform keys: [rigid cape before](../../screenshots/skeletal-mesh/cape-before.png), [bending mesh cape after](../../screenshots/skeletal-mesh/cape-after.png).

An animation's `events` load into `Animation.Events` as `AnimationEvent` values. `Update` calls `Skeleton.OnEvent(animation, name)` for every event the step plays past, in time order: an event at `0` fires on the first step after `Play`, a looping animation fires its events once per pass (several passes in one long step fire each pass), and a one-shot animation fires the events at its end on the step that finishes it. Only the incoming animation of a crossfade fires events. `Skeleton.OnEventData(animation, event)` receives the whole `AnimationEvent` with its `Int`, `Float` and `String` payloads, right after `OnEvent` when both are set, so a footstep can say which foot (`{time: 0.1, name: footstep, string: left}`) without a separate event name per foot. The payload keys match Spine's event keys.
