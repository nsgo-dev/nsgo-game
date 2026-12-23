### Fixed

- `game/editor`: Apply to Source and merge-conflict resolution keep every override field (such as `morphWeights`, `nodeMasks`, `castShadow`, `subdivide`, `array`, `layers` and `groups`) instead of dropping those they did not list, a layer override that only sets camera-follow, limit, isolate, cache, or Y-sort fields is no longer deleted as empty, and the inspector lists and reverts every overridden object and layer field (#4961).
