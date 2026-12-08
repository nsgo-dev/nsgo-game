### Fixed

- `world3d/csg`: booleans with default-resolution built-in primitives, such as the default 24 x 12 sphere, no longer fail with `ErrComplexityLimit`; a boolean that is still too complex (for example a sphere, capsule or torus well above its default resolution) now stops on the polygon budget with a message saying to lower the primitive's segments or rings (#3098).
