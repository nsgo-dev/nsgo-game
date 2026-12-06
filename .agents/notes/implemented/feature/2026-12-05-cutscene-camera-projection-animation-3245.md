# Agent Note: Cutscene camera projection animation

Status: implemented

## Problem

3D camera animation tracks could only modify object transforms. Lens curves such as field of view, orthographic height, and clip planes silently became component lookups, so they had no effect and could not be restored across seeks (#3245).

## Decision

Animation tracks explicitly recognize `camera.fov`, `camera.orthoHeight`, `camera.near`, and `camera.far` on objects with a typed 3D camera. Values blend from effective defaults, are clamped to valid projection ranges (with `far` pushed past `near`, compared against the effective far plane so an unset `far` counts as 1000), and are written to both the scene document's `ObjectDoc.Camera` and the copied `scenemodel.Camera.Doc`. Camera evaluation runs after animation tracks, so a camera-track clip's `fov` keeps precedence for its pose, and `useCamera` and `SceneCamera` read the keyed `Doc`.

The camera fields are snapshotted from the built camera whenever the object has one, even when the snapshot already exists for a private `ObjectDoc` made from a node with no scene object. Each pose restores both copies first, so `Seek` is order-independent, ease weights blend from the rest lens, and `hold: false` restores fields that were nil in the scene.

The timeline's own camera (`Camera3D`) only picks up the keyed lens when it starts from the scene's camera that the curves key: the player records the object `initCam3D` was taken from (`Built.ActiveCameraObject` or the doc's current camera) and, when a curve keys that object, rebuilds only `initCam3D`'s projection from it on every pose. A `GameplayCamera` base, or a curve on another camera, leaves the base camera and `Camera3D` untouched until a `useCamera` clip selects the keyed camera.

On an additive clip (`blend: add`, from #3336) the lens curves follow the other numeric channels: the weighted key is added to the current value and the sum is clamped like a replaced value. Their keys are offsets, so validation only requires them to be finite; the absolute range checks apply to replace clips.

Objects with only a component-map entry named `camera` retain the generic component behavior and never mark the timeline's camera as animated. Typed cameras reject unsupported properties, projection mismatches, and key values out of range during player construction, with a `loaderr` field path at the track's `property` or the key's `value` and a fix line.

## Alternatives considered

- Mutating only `sceneformat.ObjectDoc.Camera`: rejected because built scene cameras keep an independent `Doc` copy and `useCamera` or `SceneCamera` would otherwise retain stale projection fields.
- Starting the timeline camera from the scene's current camera whenever any `camera.*` curve exists: rejected because it replaced `GameplayCamera` for the whole cutscene and changed `Camera3D` even when the keyed camera was not the one shown.
- Following the keyed camera's node transform in `Camera3D` as well as its lens: rejected to keep the base camera's pose behavior unchanged; a dolly zoom that moves the camera plays through `useCamera`, which reads the node.
- Adding new camera-track clip actions for every projection field: rejected because it cannot express multi-key resource curves and duplicates animation interpolation.

## Consequences

Camera lens curves participate in deterministic `Seek`, clip blending, and reset behavior on Doc-only and Built-only targets. Tests cover bezier sampling against `resource.Animation.Sample`, seek order with ease weights, `hold: false` restore of a nil field, orthographic height and clip planes, overshoot clamping, `useCamera` with a `GameplayCamera`, additive offsets and their clamp, the component-map path, each validation error's field, and software-GPU golden renders of a push-in, an orthographic reframe, and a dolly zoom.
