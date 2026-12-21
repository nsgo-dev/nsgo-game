### Added

- `tooling/bench`: steady-state multi-frame GC-pause (`p99_gc_pause_us`, `max_gc_pause_us` via `runtime/metrics` `/gc/pauses:seconds`) and per-frame allocation (`max_allocs_per_frame` via `testing.AllocsPerRun`) budgets in `game bench`, with `tools/benchmarks/render3d-frame-baseline.yaml` gating `render3d`, `scenemodel`, `anim3d`, and `worldsync` in nightly CI (#4440).
- `tooling/sizecheck`: Brotli (`brotli_bytes`, `max_brotli_bytes`) budgets, pure-Go WASM per-package and top-symbol size attribution with baseline deltas, mini-game main-package/subpackage cap checks (`-kind minigame` and 4 MiB main-package caps), and `./internal/sizeprobe3d` + `tools/benchmarks/web3d-budget.json` gated in nightly CI (#4440).
