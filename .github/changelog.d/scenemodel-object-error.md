### Added

- `scenemodel`: `Build` returns a `*scenemodel.ObjectError` carrying the failing object's `Layer` and `Object` ID when one object of a layer, or its envelope skin, fails to build, so tools find it with `errors.As` instead of parsing the message; the message text and the wrapped `*sceneformat.FieldError` are unchanged (#3692).
