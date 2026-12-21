### Fixed

- `particles`: `UnmarshalConfigJSON` refuses unknown keys, and both JSON loaders refuse data after the object (#4569).
- `particles`: YAML emitter definitions read integers with leading zeros and inconsistent indentation as yaml.v3 does, whatever other keys the file holds (#4569).
- `particles`: 2D definitions refuse sub-emitters nested deeper than the 4 levels that fire (#4569).
- `particles`: 3D load errors name the full field path, such as `emitters3d[1].config.colliders[0]` (#4569).
- `particles`: `MarshalEffectYAML` saves effects whose bound flipbook, `innerRadius` or `stretchMin` fields it used to refuse (#4569).
- `particles`: 3D colliders and attractors refuse an `sdf`, `heightGrid` or `vectorField` their kind does not use (#4569).
