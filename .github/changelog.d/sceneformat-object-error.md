### Added

- `sceneformat`: an error from one object of a layer, in `Build`, `Instantiate`, `NewInstancePool` and `InstancePool.Spawn`, `SpawnEntities`, `BuildNodes3D`, `Dependencies`, sound emitter building and `Validate`'s sheared-sprite check, is a `*sceneformat.ObjectError` carrying the layer's name and the object's ID, so tools find the failing object with `errors.As` instead of parsing the message; the message text, the `errors.Is` cause and any wrapped `*sceneformat.FieldError` are unchanged (#3700).
