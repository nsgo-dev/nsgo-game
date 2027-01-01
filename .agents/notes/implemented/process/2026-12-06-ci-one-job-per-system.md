# Agent Note: CI runs one job per system on pull requests and the heavy checks nightly

Status: implemented

## Problem

The job layout below is superseded in part by [Check and examples (Linux) split in three](2027-01-02-check-and-examples-split.md): `check` is now `Vet (Linux)`, `Check (Linux)` and `Examples (Linux)`.

nsgo-dev is a GitHub Free organization: every repository shares twenty concurrent jobs, five of them on macOS. Minutes cost nothing (public repositories on standard GitHub-hosted runners), but concurrency does. After CI moved from Depot to GitHub-hosted runners on 2026-12-05 ([GitHub-hosted runners](2026-12-05-github-hosted-runners.md)), no Check, Test, Quality or Examples run of a pull request completed for a day: on 2026-12-06 there were 177 queued or running runs holding 1,684 queued jobs, the median queued job about 280 minutes old.

Each pull request opened about a hundred jobs, counted from the workflows and from the jobs API (the Depot-era samples are fifteen successful and fifteen failed pull request runs per workflow, ending 2026-12-04; minutes are each job's started-to-completed time, rounded up per job):

| Workflow | Jobs per code pull request | Runner minutes (Depot-era median of full runs) | Share of the queued jobs on 2026-12-06 |
|---|---|---|---|
| Test | 59 (scope, 9 race shards, Linux, 6 Windows shards, 2 tools, TypeScript, Postgres, template list, 27 templates, 6 template servers, 2 versus2d, Windows CRLF, aggregate) | 205 (142 Linux, 63 Windows) | 709 of 1,684 (42%) |
| Examples | up to 50 (scope, 19 Linux and 19 Windows examples, macOS, 8 single-purpose jobs, aggregate); 20 in the median queued run | 76 | 413 |
| Quality | 15 | 40 | 294 |
| Check | 13 | 30 | 248 |
| CodeQL, Website, Notes, Changelog | 5 | 27 | 20 |
| Total | about 100 to 140 | about 380 | |

Test was the largest by both counts, as expected, and the Examples workflow's per-example Linux and Windows matrices the second. A job's own work was often shorter than its overhead: the 27 template jobs ran 0.8 minutes each, most of it checkout, setup and a cold build of the same dependencies. `rerun-lost-runner-jobs.yml` added a run each time a CI run failed, and reran failed jobs into the same queue.

## Decision

- **One CI workflow, one job per system.** `.github/workflows/ci.yml` replaces `check.yml`, `test.yml`, `examples.yml`, `quality.yml` and `notes.yml` on pull requests and pushes to `main`:
  - `Classify change scope` (`scope`) runs `go run ./internal/ciscope -examples` and gates the rest.
  - `Test (Linux)` (`linux`): the root suite, the tools module, the Postgres stores (service container), the TypeScript wire codecs, the input recordings, every template's game against its pinned modules with its gallery cover and playtest, the templates that serve themselves built for `linux_x64` and `web`, versus2d's determinism under WebAssembly, and the agent notes' checks; on a documentation-only change, the light lane instead.
  - `Check and examples (Linux)` (`check`): gofmt, the generated files, `nsgo check` for `macos`, `windows`, `linux`, `android` and `web` one after another, each with a build cache of its own that is removed after it (one shared cache ran the filesystem out of inodes, [iOS vet and parallel lanes](2026-12-04-ios-vet-with-ipa-budget-and-parallel-lanes.md)), staticcheck, nilness, govulncheck, the exported API comparison, and the selected examples' tests and checks, game check, Cave Run's web bundle and mod kit, the tutorial's web builds and Field Medic's release build.
  - `Test (Windows)` (`windows`): the root suite and the tools module unsharded, a template cloned with `core.autocrlf=true`, and the selected examples' tests. On a pull request it tests only the packages the change can affect on Windows ([Test (Windows) tests the affected packages](2026-12-14-windows-tests-affected-packages.md)).
  - `Test (macOS)` (`macos`): the iOS vet, versus2d's determinism on arm64, Cave Run's and the tutorial's tests on macOS and every selected example's iOS check.
  - Work steps after the first carry `!cancelled()`, so one failure does not hide the next check, and the job still fails.
  - There is no aggregate `Required CI` job: no branch protection or ruleset requires a check in this repository, and each aggregate was a job of its own.
- **Pushes are classified too.** `internal/ciscope` diffs a push against `github.event.before` (`diffBase`) as it diffs a pull request against its base, so a push to `main` runs the examples it can affect rather than all of them; a push that creates the branch, a manual run and a `workflow_call` from the nightly run are full. Its `mobile`, `mobile_smoke` and `web_smoke` outputs are gone with the jobs they gated.
- **The heavy checks run nightly.** `.github/workflows/nightly.yml` runs at 17:00 UTC and on `workflow_dispatch` on any branch. It calls `ci.yml` (full scope, every example), and runs the nine race shards, the whole suite and tools module on macOS with the iOS IPA budget and Cave Run's Steam depots on one Mac, the performance baselines, the four Linux size budgets and Starburst's startup budget, the four fuzz legs, the iOS simulator, Android emulator and Chromium smoke runs, and NetArena's load test. Benchmarks and size budgets compare with the commit the branch was at 24 hours before (the `base` job, or the dispatch input), so a night reports what the day's merges changed. `TestNightlyFuzzTargets` (formerly `TestQualityFuzzTargets`) reads the fuzz matrix there.
- **The other workflows start only for their inputs.** CodeQL on a pull request runs the Go analysis alone, and only when Go files, module files or its workflow change; the actions-language analysis runs on `main` and daily. The website builds on a pull request only for `website/`, `docs/`, `tools/gameapi/`, the site's packages or its workflow; `main` keeps the wider path list (Go packages for the API reference, examples for the playground, template metadata). The admin console's Chromium smoke runs on `main` and by hand, not on pull requests. The release workflow's pull request trigger (`cmd/editor/`, its own files) is unchanged: it fired on five commits in the two weeks before.
- **`rerun-lost-runner-jobs.yml` is removed.** All four lost-runner jobs it was written for ran on Depot; in the day after the move to GitHub-hosted runners, two runs in the repository had a second attempt. With a hundred jobs queued per pull request, it reran failed jobs into the back of the same queue and started a run of its own for every failed CI run. A lost runner now costs one system's job, which a push or a manual rerun repeats.
- **Caches are keyed per job and by content.** `.github/actions/setup-go` sets up Go without setup-go's cache and restores the module and build caches under `go-<os>-<arch>-<go version>-<job>-<hash of every go.sum>-<UTC day>`, falling back to the same go.sum hash and then to the job; `.github/workflows/cache.yml` builds and saves it on `main` once a day ([Go caches built by a cache workflow](2026-12-14-go-caches-built-by-cache-workflow.md)), and every other run only restores. setup-go's own cache keyed only on the OS and go.sum, so the first job to finish saved its build cache for every other job on that OS. The fish packages are kept as `.deb` files under a key naming the package list and installed without `apt-get update`, falling back to apt when they no longer install; actionlint's binary is kept under its version; Playwright's Chromium under the Playwright version; Bun's package cache for the website under `bun.lock`'s hash. The Android SDK, emulator image and NSGo's pinned downloads were already cached.
- A new commit on a pull request cancels its older CI run, as before; a push to `main` does not cancel the previous push's run.

## Job counts and runner minutes

Per pull request after the change, counted from the workflows:

| Pull request | Jobs before | Jobs after |
|---|---|---|
| Go code, no documentation | about 100 to 140 | 7: `scope`, `Test (Linux)`, `Check and examples (Linux)`, `Test (Windows)`, `Test (macOS)`, Changelog, CodeQL (Go) |
| Go code with `docs/` pages | as above | 8: the seven and the website build |
| Documentation only | about 90 (every job of Check, Test and Quality, template matrices included, starts only to skip its steps; Examples' scope and aggregate; Notes, Changelog, Website) | 3 or 4: `scope`, `Test (Linux)` in the light lane, Changelog, and the website build when `docs/` changed |

Runner minutes per full code pull request, estimated from the Depot-era per-job medians above (runner-for-runner, `depot-ubuntu-24.04-4` and the GitHub-hosted public `ubuntu-24.04` both have four vCPUs): about 380 before; after, about 40 for `Test (Linux)` (the root suite 12, tools 4, templates and template servers about 20 once they share one build cache), 20 to 60 for `Check and examples (Linux)` depending on the examples selected, 60 to 85 for `Test (Windows)` (the six shards and the tools job summed to 57 minutes, each with its own cold build), under 10 for `Test (macOS)`, and about 15 for scope, CodeQL and Changelog: about 150 to 210. The removed minutes are the race shards (85), the fuzz legs (14), the budgets and benchmarks (17), the smoke runs (16) and the per-job setup of the matrices; the nightly run spends them once a day instead of once per push. These are estimates until the first runs of `ci.yml` report.

## Coverage

Nothing that ran on a pull request before is dropped; it moved to a job of `ci.yml`, to `main` or to the nightly run:

- The secrets and privacy scan runs in `Test (Linux)`: in the full lane through `./...`, in the light lane through `internal/repocheck`. The golden rendering tests and the OpenAPI tests are part of `./...` and lose their separate steps.
- The Postgres stores still run one store at a time against one database, as their tables share names.
- `TestServerWorldTypeScriptE2E` runs in the root suite with `REQUIRE_BUN_E2E=1`, so missing Bun fails it rather than skipping it.
- Race, fuzzing, benchmarks, size and startup budgets, the smoke runs, the load test and the Steam depots run nightly on `main`; the macOS suite and the IPA budget, which ran on `main` pushes, run nightly too. A regression one of them catches is found within a day of its merge, against the day's commits rather than one pull request.
- The website's API reference and playground build on `main` for a change to Go packages or examples; CodeQL's actions analysis on `main` and daily; the admin console's browser smoke on `main`.

## Alternatives considered

- **Keep the workflows and shrink each matrix**: the queue is in jobs, and every matrix leg pays checkout, toolchain setup and a cold build; fewer legs per workflow still leaves five workflows each with a scope job and an aggregate.
- **`paths-ignore` for documentation instead of the scope job**: saves one job on a code pull request, but a documentation change that edits a copied command (`documentationContractChanged`) would run nothing, the light lane's docs tests and notes checks would need a second workflow, and Windows and macOS would start for every pull request that touches code and docs.
- **A merge queue for the heavy checks**: the repository has no ruleset or branch protection to enable one with (its only ruleset is disabled), and merges land one by one many times a day, so a queue would run the heavy checks per merge, far more often than nightly.
- **Run the heavy checks on every push to `main` instead of nightly**: `main` took between 85 and 863 commits a day in the week before, in dozens of pushes, each starting the full set again.
- **Keep Windows sharded on pull requests**: halves its wall-clock time, but each shard rebuilt the same dependencies cold, and six shards plus the tools job were seven of a pull request's jobs.
- **Keep `rerun-lost-runner-jobs.yml`**: still turns a lost runner green without a push, but its premise was a Depot failure mode, and it feeds the queue it waits in.

## Consequences

- A code pull request opens seven jobs instead of about a hundred, and about half the runner minutes, so the shared pool runs several pull requests at once instead of queuing each for hours.
- One job runs longer than any of the shards it replaces: `Test (Windows)` took about an hour, so a run's wall-clock time followed Windows, until it became a check over jobs of its own on 2027-01-02 ([Test (Windows) on Blacksmith, in parts](2027-01-02-windows-on-blacksmith.md)).
- A failure shows as a failed step inside a system's job rather than as a named check; the step names and `::error::` lines carry what the job names used to.
- Race conditions, fuzz crashes, benchmark and size regressions and smoke-run failures surface the night after a merge rather than on the pull request; whoever reads the nightly run's failure finds the day's commits in its comparison commit.
- Branch protection, if added later, can require `Test (Linux)`, `Check and examples (Linux)`, `Test (Windows)` and `Test (macOS)`; on a documentation-only pull request the last three are skipped, which GitHub counts as passing.
- New checks go in the job of their system or in `nightly.yml`, which `AGENTS.md` states.
- `Test (Linux)` outgrew one job once Linux jobs no longer queued: it is a check over three jobs since 2027-01-02 ([Test (Linux) in parts](2027-01-02-test-linux-in-parts.md)).
