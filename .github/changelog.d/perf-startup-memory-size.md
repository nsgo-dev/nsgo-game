### Changed

- `pkg/physics` and `pkg/physics3d`: parallel island solvers now dispatch through a shared reusable worker pool (`internal/workpool`), eliminating per-step goroutine creation and steady-state heap allocations when `Workers > 1`.
- `pkg/pathfind`: `AStar` merges `seen`/`closed` into a single generation array, stores `parent` and `heapPos` as `int32` (cutting 1024×1024 working-set memory from 32 MiB to 20 MiB), and unrolls 4-ary heap `siftDown` for faster searches.
- `pkg/pathfind3d/navbake3d`: `detailBuilder`, `meshFromPolys`, and `simplifyContour` reuse scratch buffers and contiguous polygon-vertex backing storage, reducing allocations and bake time without changing baked output.
- `pkg/l10n`, `pkg/a11y`, `pkg/editor`, `pkg/sceneformat`, and `pkg/sprite`: cached parsed built-in locale tables, eliminated double map allocation and redundant template parsing in `Catalog.ApplyStringTable`/`LoadYAML`/`LoadJSON`, made `sceneformat`'s `smallItoaTable` lazy with single-buffer allocation, and cut allocations in `sprite.LoadAtlas`.
- `pkg/online/leaderboard`: hid `Service.selfHost` behind a private interface and stubbed desktop-only Steamworks/EOS provider paths on `js/wasm` so web builds that do not use them omit their code.
