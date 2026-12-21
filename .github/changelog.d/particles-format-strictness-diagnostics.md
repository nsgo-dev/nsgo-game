### Fixed

- `game/particles`: enforce strict unknown-field and trailing-data checks in 2D/3D JSON decoders, align the fast 2D YAML decoder with `yaml.v3` on leading-zero numbers and child indentation, match 2D sub-emitter load depth to the runtime limit of 4, preserve full field paths and line numbers in 3D load errors, refuse mismatched 3D collider/attractor payloads, and round-trip bound inactive or zero-default effect sections through `MarshalEffectYAML` (#4569).
