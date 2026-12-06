# Agent Note: Scene per-object transform limits enforced on build and after cutscene posing

Status: implemented

## Problem

Scene files had no way to declare per-object range bounds on local position, rotation, or scale (#3255). Every cutscene pose track (`actor`, `animation`, `aim`, `ik`) wrote unclamped values straight into `sceneformat.ObjectDoc` and `scene3d.Node.Local`, so overshooting easings, blended clips, `move3d` paths, or `ik` solves could push objects past mechanical bounds (doors, pistons, floor clearance, squash-and-stretch limits) without a declarative guard in the scene file. Neither the 2D `bound` motion behavior (which constrains 2D position to the scene or view rectangle during gameplay stepping) nor `ik` track hinge/cone limits (which apply only to two-bone IK joints) covers per-object local transform clamps across 2D and 3D builds and cutscenes.

## Decision

`sceneformat.ObjectDoc` and `sceneformat.ObjectOverride` gain an optional `Limits map[string]TransformLimit` (`yaml:"limits,omitempty"`) in `pkg/sceneformat/limits.go`:

- Allowed keys are the ten local transform fields as written in YAML: `x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, and `scaleZ`. Each value holds optional `Min` and `Max` `*float32` bounds in parent local space (radians for rotations).
- Validation refuses unknown property keys, non-finite bounds, and `min > max` with `*FieldError` paths (which `ParseWith` and `game check` locate to file/line/field). Both `sceneformat.SceneSchema` and `tools/gameschema` emit an explicit 10-property schema referencing `#/definitions/TransformLimit` with `additionalProperties: false`.
- `ObjectOverride.Limits` merges key by key (like `Components` and `Properties`); setting a property's limit to `{}` clears an inherited bound on that key. Three-way scene merge (`pkg/sceneformat/merge.go`) merges `Limits` per property and per `min`/`max` bound.
- Build clamping is non-mutating: `ObjectDoc.LocalTransform` (2D), `sceneformat.ObjectLocalTransform3D` (3D), the top-level sprite/emitter/skeleton fast paths in `pkg/sceneformat/build.go`, and `LightmapSceneHash` in `pkg/sceneformat/lightmap_hash.go` clamp read values against `o.Limits` without mutating the caller's `SceneDoc`. This covers `sceneformat.Build`, `BuiltObject.Sync`, `sceneformat.BuildNodes3D`, `scenemodel.Build`, `scenemodel.BuildObject`, and lightmap invalidation in one place.
- Cutscene enforcement runs in `pkg/cutscene/timeline_limits.go` as the final pose step on both `Update` and `Seek`:
  - In 3D (`applyPose3D`), `applyLimits3D` runs after actors, animations, activations, `driver`, `parent`, `copy`, `aim`, `ik`, `splineik`, and `spring` tracks, and before `OnActorPose3D` and `evalCamera3D`. Rotation limits clamp the Euler values written into `ObjectDoc` (after `sceneRotFromQuat` for quaternion-writing tracks), then rebuild `scene3d.Node.Local.Rot` via `ObjectLocalTransform3D` when a rotation limit triggered, leaving unconstrained channels untouched.
  - In 2D (`applyPose`), `applyLimits2D` runs after actors, animations, activations, and `driver` tracks, and before `evalCamera`, calling `BuiltObject.Sync` and updating `curActors` when clamped.
  - Camera target lookups (`worldPos3DAt` and `worldPos3DAtTime` in 3D, `targetPos2DAt` in 2D) clamp target positions against object `limits` (reading the live clamped node/document position in 3D at `at == posedAt` and clamping evaluated poses at `at != posedAt`, while keeping 2D camera target evaluation on the actor track clamped to `o.Limits`), so cameras targeting a limited object always frame the clamped position.

## Alternatives considered

- Mutating `ObjectDoc` inside `scenemodel.Build` and `sceneformat.Build`: would avoid clamping inside `LocalTransform` / `ObjectLocalTransform3D`, but would silently alter caller-owned documents before save/encode in the editor or tests.
- Clamping inside each track writer (`applyAnimNumeric`, `writeActor3D`, `writeLocalRot3D`): would make blending order-dependent when multiple animation clips or actor+animation tracks combine on the same object, and would duplicate clamping logic across four writers instead of enforcing once at the end of the pose stack (matching Blender's Limit constraints).
- Using a 10-field struct instead of `map[string]TransformLimit`: would rely solely on YAML `KnownFields` for unknown keys and complicate key-by-key override merging and partial clearing with `{}`.

## Consequences

Every scene build (2D and 3D) and timeline cutscene (`Update` and `Seek`) enforces declarative per-object transform bounds consistently, with zero overhead for objects without `limits` (`len(p.limitedOrder) == 0`). Clamping an `ik` joint (`upper` or `lower`) via object `limits` runs after `evalIK` with no re-solve, so `end` can sit off its goal (matching Blender's constraint stack order; use `ik` track `limits` for in-solver hinge/cone bounds). World-space limits and Blender's "affect transform" option remain out of scope. This extends [the cutscene ik track note](2026-12-04-cutscene-ik-track.md).
