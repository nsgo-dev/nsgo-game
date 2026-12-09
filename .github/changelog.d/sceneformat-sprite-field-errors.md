### Added

- `sceneformat`: when `Build`, `Instantiate` or `NewInstancePool` fails because a sprite's atlas has no frame of the name it gives, or because its atlas does not load, the `*sceneformat.ObjectError` for the object now wraps a `*sceneformat.FieldError` whose path ends at the object's `sprite.frame` or `sprite.atlas`, and a missing frame matches the new `sceneformat.ErrMissingFrame` with `errors.Is`; the messages and the atlas loader's wrapped error are unchanged (#3706).
