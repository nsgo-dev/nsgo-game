### Changed

- `camera`: `BlendDef.Curve` is a `BlendCurve` interface that `*resource.Curve` satisfies and `BlendDef.Interp` comes from `resource/interp`, so `camera` no longer links `resource`, glTF, 3D physics or UI widgets, and a keyless curve now counts as absent (#4192).
- `resource`: `Interp` and its modes move to the standard-library-only `resource/interp`, with `resource.Interp`, `Interps` and every `InterpXxx` forwarding to it, and `(*Curve).KeySpan` reports the key time span (#4192).
- `editor`: `(*Editor).SetKeyInterp` takes `resource.Interp`, now an alias of `interp.Interp`, so callers compile unchanged (#4192).
