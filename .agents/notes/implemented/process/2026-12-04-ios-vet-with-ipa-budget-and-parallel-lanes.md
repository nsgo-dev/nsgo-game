# Agent Note: iOS vet on the IPA budget Mac, one vet target per VM, and sharded loader fuzzing

Status: implemented

## Problem

The Check workflow's pull request wall time was 55.0 min at p50 and 101.7 min at p90 over 40 runs, and its macOS job finished last in 38 of them. That job, `Build and vet (iOS)` on `macos-15`, ran `go tool nsgo check -target ios,ios_simulator` for about 2.4 min of work after queueing 50.6 min at p50 and 98.2 min at p90 for a Mac. The Quality workflow already asked for a second Mac on the same commit, `ios-size-budget`, with the same checkout, the same Go setup, the same `full` gate and the same events, and it compiles the same `ios` packages for `./internal/sizeprobe`.

On Linux, the `check` job vetted five targets in a row on one VM and cleared the build cache after each, a workaround for inode exhaustion, so it ran as long as all five together. Quality's `fuzz` job ran 54 explicit 10-second fuzz steps on one VM, about 12.5 min, and was the last Quality job in 14 of 20 pushes to `main`.

## Decision

- **iOS vet joins the IPA budget job.** `check.yml` has no macOS job. `quality.yml`'s `ios-size-budget` job, named `iOS vet and IPA size budget`, runs on every event and runs `go tool nsgo check -target ios,ios_simulator` in a `Build and vet iOS` step before the IPA build, gated on `needs.scope.outputs.full == 'true'`. The IPA step runs under `needs.scope.outputs.full == 'true' && github.event_name != 'pull_request' && !cancelled()`: the IPA budget stays on `main` and manual runs only, as the change that kept pull requests off the macOS runners decided, and a vet failure still reports the budget. That change made the whole job main-only and let `Quality Required CI` accept its skip on a pull request; since the job now carries the only iOS vet, it runs on pull requests again and the aggregator's exception is gone, so it fails on any non-success. The job id stays `ios-size-budget`, so the aggregator's needs and the docs' job id are unchanged.
- **One vet target per VM.** `check.yml`'s `check` job is a matrix, `Build and vet (<target>)`, over `macos`, `windows`, `linux`, `android` and `web` on `ubuntu-24.04` with `fail-fast: false`; each leg runs `go tool nsgo check -target <target>`. The build-once `nsgo` binary and the `go clean -cache` after each target are gone: one GOOS per VM is what keeps the build cache's inode use down. Each leg prints `df -h / && df -i /` after the vet; that step stays for one release cycle to confirm the headroom and is then removed.
- **Generated files in their own job.** A `generated` job, `Formatting and generated files`, carries every other step of the old `check` job with its condition unchanged: gofmt, the Depot runner label lint (unconditional), `tools/gameschema`, `tools/clipinventory`, the netplay wire codecs, the OpenAPI tests and `consolebuild`. `Required CI` needs `generated` and `check`; `needs.check.result` is the result of the whole matrix.
- **Sharded loader fuzzing.** `quality.yml`'s `fuzz` job is a four-leg matrix, `Fuzz file loaders (1/4)` to `(4/4)`, on `ubuntu-24.04` with `fail-fast: false` and a 25-minute limit. Each `include` entry carries a `leg` and a multi-line `targets` string of `<package> <FuzzName>` lines, one per former step. One step reads the lines and runs `go tool nsgo test ./<package> -- -run='^$' -fuzz='^<FuzzName>$' -fuzztime=10s` for each, in a `::group::`; a failing target logs `::error::` and the loop goes on, and the step exits non-zero at the end if any target failed.
- **Guarding the hand split.** `internal/repocheck`'s `TestQualityFuzzTargets` parses the `fuzz` matrix and fails when a listed pair names no `func <FuzzName>(f *testing.F)` in that package's `_test.go` files, when a pair is listed twice, or when a line is not `<package> <FuzzName>`.

This replaces the explicit-step layout of [the shared allocation-bounded fuzz harness note](../testing/2026-12-01-loader-fuzz-coverage-and-alloc-bounds.md); a new loader target is now one line in a leg instead of a step. The `apple` job described in [the CI scope note](2026-11-28-ci-scope-required-check.md) no longer exists.

## Leg balance

Legs are balanced by measured step time (`LoadAtlas` 22 s, `ParseManifest` 18 s, the assetcheck scene target 16 s, `ParseScreen` 15 s, the others 12 to 14 s), at 13 or 14 targets and about three minutes of fuzzing each. A package's targets never span two legs (for example `pkg/tilemap`, `pkg/tooling/assetcheck`, `pkg/online/netplay`, `pkg/world3d`), so each package's fuzz binary compiles once. A new target goes in the leg that already holds its package, or else in the lightest leg.

The workflow layout above is superseded in part by [CI one job per system](2026-12-06-ci-one-job-per-system.md): pull requests and pushes run `.github/workflows/ci.yml`, one job per system, and the heavy checks run in `.github/workflows/nightly.yml`; what this note decides about the fuzz legs and their guard still holds there.

## Alternatives considered

- **Keep `apple` in Check and only parallelize Linux** — keeps each workflow self-contained and the iOS vet's check name unchanged. Rejected because the iOS Mac queue is what bounds Check's wall time, and on `main` two Macs per commit doubled the exposure to that queue for 2.4 min of work that the IPA budget's Mac does in about 40 s more, since the IPA build reuses the packages the vet compiles.
- **Move the IPA budget into Check instead** — equally removes one Mac. Rejected because the budget belongs with Quality's other size budgets, its docs and job id (`ios-size-budget`) are referenced from `docs/*/package-size-budgets.md`, and moving it would change which aggregator reports a size regression.
- **Keep all five Linux targets on one VM, without clearing the cache** — saves VM setups. Rejected because that is exactly the layout that ran out of inodes on the web target.
- **One VM per fuzz target, or discovering `Fuzz*` functions dynamically** — the per-target matrix would pay a Go setup and a package compile 54 times; discovery would pick up nearly 200 `Fuzz*` functions, most of them property fuzzers rather than loaders. A fixed four-way split with a repocheck guard keeps the target list explicit at a quarter of the wall time.

## Consequences

- **Benefits**: Check requests no macOS VM, so its wall time is bounded by one Linux vet target or the generated-files job, about 3 to 5 min instead of 55 min p50. A push to `main` asks for one Mac for the iOS vet and the IPA budget instead of two; a pull request still asks for one, now in Quality instead of Check. Quality's non-macOS bound moves from fuzzing (12.5 min) to `Performance baselines` (about 7 min).
- **Costs and known limits**: about seven extra small Ubuntu VM setups per run, 15 to 30 s each; the iOS vet's result now appears under Quality, not Check, so an iOS vet failure fails `Quality Required CI`, and on a pull request Quality, not Check, waits for the Mac queue; the fuzz leg split is by hand and needs rebalancing when a leg grows well past the others.
- **Coverage**: the same vet command runs on the same runner label behind the same gate and events for every target, every generated-file, schema and OpenAPI check still runs under the same condition, and all 54 fuzz targets still run with exactly `-run=^$ -fuzz=^<FuzzName>$ -fuzztime=10s` on the same 4-vCPU class, one at a time per VM. Pushes to `main` run everything.

## Verification

- `actionlint .github/workflows/check.yml .github/workflows/quality.yml` passes.
- `go tool nsgo test ./internal/repocheck -- -run TestQualityFuzzTargets` passes, and fails when a target is misspelled or listed twice.
- On a pull request run, the four fuzz legs show 54 `::group::` sections in total, `ios-size-budget` shows the vet output and the budget summary, and `Required CI` and `Quality Required CI` both report.
