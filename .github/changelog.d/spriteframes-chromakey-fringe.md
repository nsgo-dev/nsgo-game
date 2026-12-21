### Added

- `pkg/tooling/spriteframes`: `KeyOptions.EdgeWidth` sets how many pixels deep into the subject `ChromaKey` despills (default 2) (#4153).

### Fixed

- `pkg/tooling/spriteframes`: `ChromaKey` no longer leaves a key-coloured fringe on anti-aliased edges: despill unmixes edge pixels against the nearest interior colour instead of shifting their hue, and removed pixels become transparent black (#4153).
