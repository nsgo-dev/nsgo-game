# Agent Note: Play glTF model animation clips on cutscene animation tracks

Status: implemented

## Problem

Timeline cutscenes could not play or deterministically scrub the animations embedded in a glTF model placed in a scene file with `model:`. `scenemodel.Build` did not expose each model object's `*gltf.Document` or its glTF node-index-to-`scene3d.Node` slice, `cutscene` `animation` clips required an external `resource.Animation` file, and actor `state` clips drove game-owned `anim3d.StateMachine` instances that do not seek to a clip-local timestamp from `TimelinePlayer.Seek`.

## Decision

Expose `Built.Models map[string]*Model` (`Doc *gltf.Document`, `Nodes []*scene3d.Node`) on `scenemodel.Built`, populating one entry per `ObjectDoc.Model` object in `Build`, `BuildObject` and `BuildPrefab`, with `nil` entries for glTF nodes `Build` did not create (consumed LOD siblings, nodes outside a `modelNode` selection, or nodes outside the active glTF scene) and for a `modelNode` node drawn on the object's own node, so a clip animating it cannot overwrite the object's scene placement with the glTF node's local transform. The entry is recorded once, in the deferred step that binds skins, so every successful `model()` path fills it.

Extend `cutscene.Clip` on `animation` tracks with `gltfClip` (mutually exclusive with `animation`). The `clipOffset`, `speed` and `loop` fields that resource animation clips already use mean the same for a glTF clip, and as for a resource a `clipOffset` past the clip's duration fails at `tracks[i].clips[j].clipOffset`. `blend: add` is refused with `gltfClip`, since the glTF path only blends over the rest pose. `NewTimelinePlayer` resolves each `gltfClip` target through `Scene3DTarget.Built.Models`, builds one `*anim3d.Player` per `(target, clip)`, and fails at `tracks[i].clips[j].gltfClip` when `Built` is nil, the target is not a model object, or the clip name is unknown (listing available clip names and wrapping `anim3d.ErrAnimationNotFound`).

At every `applyPose` (`Update`, `Seek` and `Skip`), the player restores the snapshotted rest transforms of all glTF nodes touched by any `gltfClip` TRS channel, evaluates each track's active or held clip purely from `clipOffset + (at - start) * speed`, calls `anim3d.Player.Seek`, and blends each touched node's sampled local transforms from its rest pose by ease weight and across overlapping tracks by normalized weight (using exact `Transform.Lerp` / `Quat.Slerp` for 1–2 contributors and hemisphere-aligned NLERP against the rest rotation for 3+).

Embedded weight channels share the drawable state used by resource morph tracks. A clip samples them from the same player as its transforms. Each frame uses the resource pose or the initial drawable weights for any influence left by the embedded tracks, then submits one complete weight vector per drawable. This preserves nonzero scene overrides and makes backward seeks independent of the last frame. External skeleton retargeting has no mapping between shape names.

## Alternatives considered

Writing each clip directly to its drawable is simpler for a single clip. With overlapping tracks this makes the last writer win and leaves stale weights when a clip ends.

- Adding a new track kind such as `gltfAnimation` was rejected because `animation` tracks already own timed clip blending (`easeIn`, `easeOut`, `hold`, `easing`) and `target` resolution; extending `animation` clips with `gltfClip` keeps the timeline schema smaller and reuses existing editor and tooling structure.
- Driving `anim3d.StateMachine` via actor `state` clips was rejected because state-machine transitions and clip time depend on previous `Update` steps rather than being a pure function of `at`, breaking deterministic `Seek`.
- Blending every node in `Model.Nodes` instead of only the nodes targeted by a clip's TRS channels was rejected because overlapping tracks animating disjoint parts of the same model would dilute each other toward the rest pose.

## Consequences

- `Seek(t)` and `Play()` + stepped `Update(dt)` produce identical glTF node transforms for rigid-node and joint hierarchies, and seeking before a clip or calling `Reset` restores every touched node's rest transform.
- Visible skeletal mesh deformation still depends on `scenemodel.Renderer` skinning support (tracked separately in #3192); because `cutscene` writes directly to `Built.Models[target].Nodes` via `SetLocal`, joint motion flows into skinned rendering automatically once #3192 reads joint world transforms.
- `pkg/tooling/assetcheck` recognizes `gltfClip` clips without treating empty `animation` as a missing file reference and flags non-model targets statically.
