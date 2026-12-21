# Agent Note: Steady-state 3D GC-pause budgets and Brotli/attributed WASM size budgets

Status: implemented

## Problem

Performance and bundle-size gates left two blind spots for 3D and Web/mini-game shipping (extending [Benchmark baseline CPU](../bug-fix/2026-12-01-bench-baseline-cpu.md) and [Cave Run size budget](../architecture/2026-11-28-caverun-size-budget-1657.md)):

1. `pkg/tooling/bench` tracked only per-operation `ns/op`, `B/op`, and `allocs/op` relative to a baseline, with no sustained multi-frame GC stop-the-world pause ceilings (`p99_gc_pause_us`, `max_gc_pause_us`) or absolute per-frame allocation caps (`max_allocs_per_frame`), and nightly CI enforced zero steady-state frame baselines on `pkg/render3d`, `pkg/scenemodel`, `pkg/anim3d`, or `pkg/online/netplay/worldsync`.
2. `pkg/tooling/sizecheck` and `internal/sizeprobe` measured only 2D WASM `raw_bytes` and `gzip_bytes`, omitting Brotli (`brotli_bytes` / `max_brotli_bytes`), 3D WASM coverage (`render3d`, `scenemodel`, `gltf`, `physics3d`), per-package / top-symbol code attribution with baseline deltas, and WeChat/Douyin mini-game main-package (4 MiB) and subpackage caps.

## Decision

We extend `pkg/tooling/bench`, `pkg/tooling/sizecheck`, `internal/gamecli`, and `.github/workflows/nightly.yml` in pure Go while preserving version 1 YAML and JSON backward compatibility and adding zero new CI runner jobs:

- **Steady-state GC-pause & frame-allocation budgets in `pkg/tooling/bench`**:
  - `MeasureFrameLoop` warms up a frame closure, measures allocations per frame via `testing.AllocsPerRun`, forces a clean `runtime.GC()`, and snapshots `runtime/metrics` (`/gc/pauses:seconds` with `/sched/pauses/total/gc:seconds` fallback, `/gc/cycles/total:gc-cycles`, `/memory/classes/heap/objects:bytes`) before and after the sustained frame loop. `GCPausePercentilesUs` computes `p99_gc_pause_us` and `max_gc_pause_us` from the delta histogram buckets (falling back to the finite lower bound for the `+Inf` top bucket).
  - `Baseline` adds an optional `frame_budget` flow mapping (`p99_gc_pause_us`, `max_gc_pause_us`, `max_allocs_per_frame`), and per-benchmark `Metrics` adds matching optional overrides as `*float64` pointers so `0` is enforced as an explicit zero-allocation ceiling while existing baselines without those keys round-trip byte-for-byte unchanged.
  - `Evaluate` enforces frame-budget caps as absolute ceilings (rather than relative `%` deltas, so a 0 us baseline never triggers `+Inf%` false failures) and fails when a budgeted benchmark omits a required GC-pause metric. `onlyTimingRegressions` in `internal/gamecli/bench.go` checks `strings.HasPrefix(res.Regressions[0], "ns/op ")` so GC-pause or allocation violations never retry as timing-only flakes.
  - Steady-state benchmarks in `pkg/render3d`, `pkg/scenemodel`, `pkg/anim3d`, and `pkg/online/netplay/worldsync` are gated against `tools/benchmarks/render3d-frame-baseline.yaml` in `nightly.yml`'s existing `benchmarks` job.
- **Brotli budgets, pure-Go WASM attribution, and mini-game caps in `pkg/tooling/sizecheck`**:
  - `MeasureWasm` computes `BrotliBytes` using `github.com/andybalholm/brotli` at `DefaultWasmBrotliLevel = 8` (matching NSGo's web builder), and `BudgetFile` adds optional `max_brotli_bytes`, `max_minigame_main_bytes`, `max_minigame_subpackage_bytes`, `top_packages`, and `top_symbols`.
  - `AttributeWasm` parses the WASM `import`, `code`, `data`, and custom `name` sections in pure Go. It reconstructs a bounded linear memory image from active `data` segments to read Go 1.20+ `pclntab` (`0xfffffff1`), recovering unmangled Go function names even from stripped `-ldflags="-s -w"` release binaries, and falls back to the WASM custom `name` section when no Go `pclntab` is present. `PackageFromSymbol` strips generic `[...]` arguments before splitting at the package boundary so generic instantiations are attributed to the defining package.
  - `LoadWasmBaselineReport` and `CompareWasmReport` attach raw/gzip/Brotli and per-package/top-symbol deltas to both JSON and Markdown reports while keeping `Measurement` comparable (`==`) and preserving compatibility with older baseline JSON files that lack `brotli_bytes` or `attribution`.
  - `InspectMiniGameDir`, `CheckMiniGameDir`, `DefaultWeChatMiniGameBudget` (4 MiB main / 30 MiB total), and `DefaultDouyinMiniGameBudget` (4 MiB main / 20 MiB subpackage / 20 MiB total) parse `game.json`'s `subpackages` / `subPackages` declarations and are exposed via `game size -kind minigame`.
  - `internal/sizeprobe3d` (referencing `render3d`, `scenemodel`, `gltf`, and `physics3d`) and `tools/benchmarks/web3d-budget.json` are gated in `nightly.yml`'s existing `web-size-budget` job.

## Alternatives considered

- **Requiring unstripped WASM builds or external `wasm-objdump` / `twiggy` for attribution**: Running external native tools breaks NSGo's pure-Go single-toolchain contract, and requiring unstripped builds would fail whenever callers pass an already-stripped `-wasm` release artifact. Parsing Go's embedded `pclntab` directly from the WASM `data` section works in pure Go on stripped `-ldflags="-s -w"` binaries with no extra build step.
- **Checking GC pauses via relative `%` regression limits in `max_regression_pct`**: GC pause durations on zero-allocation steady-state loops are often `0 us`, where any relative percentage delta against `0` yields `+Inf%` on a single minor runtime pause. Absolute microsecond ceilings (`p99_gc_pause_us`, `max_gc_pause_us`) and absolute `max_allocs_per_frame` caps avoid false failures while directly matching frame-time budgets.
- **Adding dedicated CI jobs in `nightly.yml` for 3D benchmarks and 3D WASM size**: Adding new runner jobs consumes shared organization concurrency slots (20 total). Adding steps to the existing `benchmarks` and `web-size-budget` jobs reuses the checked-out worktree and Go toolchain cache with zero extra jobs.
- **Bumping `bench.FormatVersion` to 2**: Existing baseline files across the repository and user projects do not use `frame_budget`. Making `frame_budget` and per-benchmark GC/frame caps optional `omitempty` fields in version 1 preserves byte-for-byte round-trips for existing files while still rejecting unknown fields strictly.

## Consequences

- **Benefits**: Nightly CI catches steady-state per-frame allocations and GC STW pause regressions across `render3d`, `scenemodel`, `anim3d`, and `worldsync`; WebAssembly reports surface Brotli sizes and actionable per-package / top-symbol deltas on stripped release binaries; 3D WASM footprint is continuously gated via `internal/sizeprobe3d`; mini-game main/subpackage limits (4 MiB main package) are enforceable in CI and locally.
- **Costs**: `pkg/tooling/sizecheck` promotes `github.com/andybalholm/brotli` (already present as an indirect dependency via `github.com/nsgo-dev/nsgo`) to a direct import in `go.mod`, and `MeasureWasm` performs Brotli quality-8 compression in addition to gzip (roughly 1-2 s on a 27 MiB 3D WASM binary). `AttributeWasm` attributes WASM `code` section bytes per Go package and symbol rather than splitting `data` section static tables per package, and relies on Go 1.20+ `pclntab` layout (falling back cleanly to the WASM `name` section if Go changes `pclntab` magic in a future release).

## Verification

Verified with `gofmt -l`, `go tool nsgo test ./pkg/tooling/bench/... ./pkg/tooling/sizecheck/...` (normal and `-- -race`), `GOOS=js GOARCH=wasm go build ./internal/sizeprobe3d`, `go tool nsgo test ./internal/gamecli -- -run 'TestBench|TestSize|TestReference'`, `go tool nsgo test ./internal/repocheck -- -run 'TestNoPrivateFindings|TestStabilityTable|TestDocGoSamples|TestCLI'`, `go run ./tools/gameschema -check`, `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/tooling/bench/... ./pkg/tooling/sizecheck/...`, `go run ./tools/changelog check`, end-to-end `game bench` on `tools/benchmarks/render3d-frame-baseline.yaml` and `game size` on `tools/benchmarks/web3d-budget.json`, and all three agent-note verification scripts.
