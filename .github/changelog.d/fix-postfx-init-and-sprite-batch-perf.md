### Fixed

- `game/postfx`: initialize the pass-through `plain` chain inside a function with `sync.Once` instead of a package-level `sync.OnceValue` so binaries that import `postfx` transitively without calling `Compile` (such as 2D games importing `pkg/a11y`) dead-code eliminate the shader compiler (~2.3 MiB raw / ~504 KiB gzipped in WebAssembly).
- `game/sprite`: avoid per-sprite `Frame` and `Sprite` value copies in `Batch.Draw`, and reset `core.Drawing` atlas buffers between iterations in sprite, bullet, and tilemap benchmarks.
