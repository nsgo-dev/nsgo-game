# Agent Note: scenemodel reports the failing object with a typed ObjectError

Status: implemented

## Problem

`scenemodel.Build` stops at the first object that fails. Since the build errors carry a `*sceneformat.FieldError`, a tool knows which field failed, but the layer and object were only in the message prefix `scenemodel: layer %q object %q: `. A tool that reports every broken object in one run, or points an editor at the object, had to match that prefix with a regular expression, which any wording change breaks silently and an object ID containing `"` makes ambiguous.

## Decision

`scenemodel.ObjectError{Layer, Object string; Err error}` is exported from `pkg/scenemodel/field_errors.go`. `Build` returns it for a failing object of a layer (`pkg/scenemodel/build.go`) and for a failing envelope skin of an object in a layer (`finalizeEnvelopeSkins` in `pkg/scenemodel/envelope_skin.go`). `Error()` formats `scenemodel: layer %q object %q: %v`, the same bytes the earlier `fmt.Errorf(... %w)` produced, and `Unwrap` returns `Err`, so `errors.As` still reaches the `*sceneformat.FieldError` and `errors.Is` the original cause.

`BuildObject` and the envelope skins it finalizes have no layer and keep returning `fmt.Errorf("scenemodel: object %q: %w", ...)`: the caller passed that one object in, so there is nothing to locate.

## Alternatives considered

- **Add `Layer` and `Object` to `sceneformat.FieldError`** — one error type for every location, but `FieldError` belongs to the scene format, whose path already says where the field is; the layer name and object ID are what scenemodel's walk was doing, and sceneformat's own errors would have to fill them too.
- **Wrap `BuildObject` failures in `ObjectError` with an empty `Layer`** — every per-object failure would be the same type, but the message would gain `layer ""` and stop matching what callers see today, and the caller of `BuildObject` already knows the object.

## Consequences

- **Benefits**: tools find the failing layer and object with `errors.As`, independent of message wording and of quotes in IDs; messages are unchanged, so existing logs and string checks keep working.
- **Costs and known limits**: `Build` still stops at the first failing object, so a tool that wants every broken object must drop the one reported and rebuild. Failures that are not per object (environment, sky, lightmap sidecar) are not `ObjectError`s.

## Verification

`TestBuildErrorsAreObjectErrors` in `pkg/scenemodel/field_errors_test.go` builds a scene with a missing material and one with a singular envelope skin joint, and checks that `errors.As` finds the `*scenemodel.ObjectError` with its layer and object, still finds the `*sceneformat.FieldError` at the field's path, and that the message equals the earlier `fmt.Errorf` form; the missing-material case puts `"` in the layer name and object ID.
