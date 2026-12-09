### Added

- `game/pkg/project`: `ErrAtlasNotFound`, which the error `Resolver.Atlas` returns for an atlas name that matches no atlas JSON matches with `errors.Is`, also through the `*sceneformat.ObjectError` and `*sceneformat.FieldError` that `sceneformat.Build` wraps it in; it matches `fs.ErrNotExist` too, keeps its message, and an ambiguous name or an atlas that does not load does not match it (#3713).
