# Agent Note: Per-object transform limits clamp the runtime transform, not the authored fields

Status: implemented

## Problem

A scene file cannot say that an object stays inside a range, such as a door that opens 0 to 110 degrees or a crate that never slides past x 2 (#3255). Agents write scenes as text and render them headless, so an overshoot only shows up as a wrong frame. The 2D `bound` motion behavior keeps an object's world position inside the scene or view rectangle and does nothing for rotation, scale, 3D or a per-object range, and `anim3d.JointLimit` covers only skeleton bones inside a `ChainIK` modifier.

## Decision

`sceneformat.ObjectDoc.Limits` is an optional `map[string]TransformLimit`, keyed by the transform field it bounds as written in the scene file (`sceneformat.TransformLimitKeys`: `x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`). A `TransformLimit` is `{min, max}`, both optional `*float32`, in the field's own units and space: the parent's local space for positions, radians for rotations, and the scale factor for scales, where an unset scale counts as 1.

Limits clamp the runtime transform and never rewrite the authored fields. `ObjectDoc.ClampLimit` holds one value inside one limit, and every place that turns an object's fields into a transform goes through it: `ClampedTransform2D` (and so `LocalTransform`, `sceneformat.Build` and the shear check in `Validate`), `SpawnEntities`, and `ObjectLocalTransform3D` (and so `BuildNodes3D` and `scenemodel.Build`). Saving a scene therefore writes back exactly what was loaded, and an editor still shows the value the author typed.

`ObjectOverride.Limits` is a `*map[string]TransformLimit` that replaces the object's whole map, as `Groups` does; an empty map clears inherited limits. Override validation runs through the same probe `ObjectDoc` as every other override field, so a bad limit in an override is refused at `overrides/<id>/limits/<key>`.

`Validate` walks the limits in sorted key order and refuses an unknown key (path `limits/<key>`), a NaN or infinite bound (`limits/<key>/min` or `/max`), and a `min` above its `max` (`limits/<key>`), so the reported error does not depend on map iteration order.

The three-way merge combines an object's limits key by key, treating each key's `TransformLimit` as one value: one side bounding `x` and the other `rotY` merge cleanly, and both changing the same key differently is a `ConflictField` on `limits.<key>`. An override's limits merge the same way when both sides set them, and as one value when a side leaves them unset. Cloning copies the `Min` and `Max` pointers too.

The cutscene timeline step from #3255 (clamping after actors, animations, activations and `ik`, before cameras, on both `Update` and `Seek`) is not part of this change; until it lands, a timeline that writes an object's fields writes unclamped values, though anything that later rebuilds a transform through `ObjectLocalTransform3D` sees them clamped.

## Alternatives considered

- Typed fields per transform property (`limits: {x: {min, max}, rotY: {...}}` as a struct with ten optional members): the schema would list the keys and the YAML decoder would refuse unknown ones for free. It was not taken because #3255 specifies a map keyed by the field names, a struct would add ten fields to `ObjectDoc`'s merge, clone and equality code for one concept, and the key set is already enforced by `Validate` with a field path.
- Clamping the authored fields at load time: every consumer would see clamped values without changes, but `Encode` would no longer round-trip the file, an editor would silently rewrite what the author typed, and removing a limit could not restore the original value.
- Merging an object's limits as one value, as `mergeScene3DPtr` does for 3D components: simpler, but two branches that each bound a different field of the same object would conflict for no reason.

## Consequences

A static scene respects its limits in 2D and 3D, including the #3255 acceptance case of a crate written at `x: 5` with `limits.x.max: 2` building at x 2. Objects without `limits` take exactly the code path they took before, since `ClampLimit` returns the value unchanged when the map has no entry. The cost is that code reading `ObjectDoc.X` and friends directly sees the authored value, not the clamped one; new transform code should use `ClampedTransform2D` or `ObjectLocalTransform3D`. `scene.v1.json` to `scene.v4.json` describe the field, but cannot list the allowed keys because the schema reflector has no `propertyNames` support; `Validate` and `game check` enforce them. `pkg/sceneformat/limits_test.go` covers the round trip, validation paths, 2D spawning, 3D transforms, override resolution and cloning, and merges, and `pkg/scenemodel/build_test.go` covers the build.
