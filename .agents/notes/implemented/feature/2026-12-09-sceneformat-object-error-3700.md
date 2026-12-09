# Agent Note: sceneformat reports the failing object with a typed ObjectError

Status: implemented

## Problem

`sceneformat` named the layer and object that failed only in the message prefix `sceneformat: layer %q object %q: `, at about fifty sites across the 2D `Build`, instancing, instance pools, entity spawning, `BuildNodes3D`, `Dependencies`, sound emitters and skeletal and 2D mesh components. A tool that reports which object of a 2D scene failed, or drops it and rebuilds to report the rest, had to match that prefix with a regular expression, as it had to for 3D scenes before `scenemodel.ObjectError` (#3692).

## Decision

`sceneformat.ObjectError{Layer, Object string; Err error}` is exported from `pkg/sceneformat/object_error.go`, mirroring `scenemodel.ObjectError`. `Error()` formats `sceneformat: layer %q object %q: %v` and `Unwrap` returns `Err`. Every site that wrote the prefix followed by `: ` now returns `objectErr(layer, id, err)`; where the old message continued with text of its own (`atlas %q has no frame %q`, `particles params: %w`, `particles atlas: %w`, `parent %q: %w`, `parent entity: %w`, `skeletal rig %q must be ...`), that text becomes `Err`, so every message keeps its bytes and `errors.Is` and `errors.As` still reach the cause.

`Validate`'s sheared-sprite check returned a `*FieldError` whose message carried the prefix. It now returns the `*FieldError` at the same path wrapping an `*ObjectError`, so `FieldError` stays the outer error (`fieldError` and `game check` read `fe.Error()` as the problem text, which is unchanged) and `errors.As` finds the object too.

These sites keep their messages and are not `ObjectError`s:

- Component `Spawn` failures in `SpawnEntitiesWith`, `Instantiate` and `InstancePool.Spawn` (`pkg/sceneformat/hierarchy.go`, `pkg/sceneformat/instance.go`) read `sceneformat: layer %q object %q component %q: %w`, with no `: ` after the object, so no `Err` reproduces the message under `ObjectError`'s format.
- `validateObjects`'s depth and empty-child-ID errors (`object %q nests children deeper ...`, `object %q child %d has an empty id`) name the parent, not a failing object, and have no `: ` either.
- Validation messages built from a `where` string (`format.go`, `modulate.go`, `smoke_domain.go`, `resolve.go`) are `*FieldError`s whose `Path` already locates the object in the document, and several do not put `: ` after the object (`%s skin requires mesh, model or csg`).

## Alternatives considered

- **Add a `Component` field, or let `Error()` drop the `: ` for a component failure** — the component spawn errors would be `ObjectError`s too, but `ObjectError` would no longer mirror `scenemodel.ObjectError`, and its message would depend on which fields are set.
- **Insert `: ` before `component` in those messages** — one more site typed, at the cost of changing text that logs and string checks see, which #3700 rules out.

## Consequences

- **Benefits**: tools find the failing layer and object of a 2D scene with `errors.As`, independent of message wording and of quotes in IDs; messages are unchanged.
- **Costs and known limits**: a component `Spawn` failure still has to be located from its message. An instance pool reports the pool's target layer with the object's ID in the pooled document, and `Instantiate` the target layer with the prefixed ID, as the messages did.

## Verification

`TestObjectErrors` in `pkg/sceneformat/object_error_test.go` covers a missing atlas frame in `Build` (with `"` in the layer name and object ID), `Instantiate` and `NewInstancePool`, a missing material file in `Build` (checking `errors.Is(err, fs.ErrNotExist)`), and `Validate`'s sheared sprite (checking the `*FieldError` path). Each case checks that `errors.As` finds the `*ObjectError` with its layer and object and that the message equals the earlier `fmt.Errorf` form.
