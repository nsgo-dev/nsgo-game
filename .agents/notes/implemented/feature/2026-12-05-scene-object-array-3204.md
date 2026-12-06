# Agent Note: Scene object array repetition

Status: implemented

## Problem

A scene file draws one primitive or glTF model per object. A row of fence posts, a colonnade or a ring of chairs had to be written as one object per copy, each with a hand-computed position and rotation, so an AI agent writing scene YAML made arithmetic mistakes and changing the spacing meant editing every copy (#3204).

## Decision

Version 4 scenes add `array` to `ObjectDoc` and `ObjectOverride`: `{count, offset, rotate, pivot}`, held as `*ArrayDoc` so "no array" and "an array" are distinct and the whole block merges, clones and overrides as one value. Copy `i` gets `T(pivot) · R(i·rotate) · T(-pivot) · T(i·offset)`, with `R` composed as `ObjectLocalTransform3D` composes `rotX`, `rotY` and `rotZ`. Each copy multiplies the step by `i` instead of chaining it, so error does not accumulate and copy 0 is the object itself.

Validation is split by what it needs. `validateArray` checks only the count range (1 to `MaxArrayCount`, 4096) and the finiteness of the three vectors, in a fixed order so the reported field path is stable; it runs on objects and on overrides. The exclusivity check against `gridMap`, `terrain` and `csg` stays in `validateModel`. The "array requires mesh or model" check lives in `checkModelRefs`, which only runs on whole objects, so an override can set `array` alone on an instanced object whose mesh comes from the base scene, and `Resolve` refuses the merged object when it has no mesh or model. `validateObject` and the `validateOverrides` version switch refuse the field below version 4, and `tools/gameschema` leaves it out of the v1 to v3 schemas.

Merge uses `mergePtr[ArrayDoc]`: every field of `ArrayDoc` is comparable, so the generic path reports one-sided changes in `MergeResult.Merged` and both-sided changes as one field conflict, like every other pointer field. `objectOwnEqual`, `objectOverrideEqual`, `cloneObjectOverride` and the lightmap hash include it.

`scenemodel` builds the copies in `builder.arrayGeometry`. With a count above 1 it creates a child node `<id>_array_<i>` of the object's node per copy and runs the mesh or model step on it, so `meshID` and material caching give every copy the same `MeshID` and `MaterialID` and they batch. The loop after the geometry switch in `builder.object` already stamps `castShadow`, `layers`, `visibilityRange`, `skipOcclusion` and `extraCullMargin` on every drawable the object appended, and `buildObjectOccluders` reads the same drawables, so copies inherit them. A count of 1 builds on the object's node directly, the same nodes as no array. The object's children are not repeated.

## Alternatives considered

### Expand the array into separate objects in sceneformat

`Resolve` could have replaced the object with `count` generated objects, so `scenemodel` would need no change. That gives every copy its own ID, which breaks cutscene `actor` tracks and scripts that address the object as one unit, and makes the resolved scene diverge from what the author wrote. Building copies as child nodes keeps one object ID and moves the whole array with its object.

### Run the full object validation on overrides

`validateOverrides` validates an override by applying it to an empty probe object. Keeping the requires-geometry check there would refuse the main override use, changing `count` on an instanced object whose mesh is in the instanced scene. `modelNode` and `modelMesh` already have the same constraint and are checked in `checkModelRefs`, so `array` follows them.

### No upper bound on count

A bound is the only thing between a typo such as `count: 1000000` and a build that allocates a million nodes. 4096 covers foliage-like rows and rings while keeping one object's expansion within what the CPU queue handles per frame; larger repetition belongs to grid maps or MultiMesh.

## Consequences

- `ObjectDoc` and `ObjectOverride` field counts in `TestMergeCoversAllDocumentFields` include `Array`, and `TestObjectOverrideCoversEveryObjectField` sets it only where the base object has a mesh or model.
- `scene.v4.json` describes `ArrayDoc`; the v1 to v3 schemas do not.
- `pkg/scenemodel/testdata/golden/array_repro.png` is the issue's repro rendered on the software GPU.
- Per-step scale, bounds-relative offsets, arrays of CSG nodes and animating `array` fields are not supported.
