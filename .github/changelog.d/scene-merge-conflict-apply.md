### Added

- `sceneformat`: `ApplyConflictField` and `ApplyObjectConflictField` resolve a scene- or object-scope merge conflict by copying the chosen side's value at the conflict's field path (#4183).

### Fixed

- `editor`: choosing Theirs on a scene-scope merge conflict about `lightmaps`, `parameters`, `parameterValues`, `partition` or a data layer now writes Theirs instead of silently keeping Mine (#4183).
