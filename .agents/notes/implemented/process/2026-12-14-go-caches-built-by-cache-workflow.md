# Agent Note: A cache workflow builds the Go caches on main, with a Cirun cache of its own

Status: implemented

## Problem

[CI one job per system](2026-12-06-ci-one-job-per-system.md) keyed each job's Go cache by job, go.sum hash and UTC day, and let each job save its cache at the end of its first run of the day on `main`. A job restored the previous day's cache, built on top of it and saved the result, and Go trims only build cache entries unused for five days, so each cache held about five days of `main`'s packages. On 2026-12-14, `main` held `go-Linux-X64-…-linux` at 4.06 GB, `go-Windows-X64-…-windows` at 3.19 GB and `go-macOS-ARM64-…-macos` at 2.04 GB (Check and examples (Linux)'s had reached 5.3 GB), plus about 2.2 GB of `setup-go-Linux-x64-…` caches saved by other workflows through `actions/setup-go`'s built-in cache. The repository was at 11.58 GB against GitHub's 10 GB, so GitHub evicted caches by least recent use and pull requests often restored none.

Moving Test (Linux) and Check and examples (Linux) to Cirun VMs (`NSGO_LINUX_RUNNER`, nsgo-dev/.cirun) made it worse for those two jobs: a VM runs as another user in another work directory than GitHub's runners, and Go's build cache keys every package outside GOROOT by its directory, so the hosted Linux cache missed on the VMs even when it was restored. Pull request runs of the two jobs on Cirun took 46 and 47 minutes.

## Decision

- **Only `.github/workflows/cache.yml` saves Go caches.** It runs on `main` daily (03:07 Asia/Tokyo) and then starts Nightly, which has no schedule of its own, on pushes to `main` that change `go.mod`, a `go.sum`, the setup-go action or itself, and by hand. Each job builds its cache from an empty one with the compiling its `ci.yml` job does: `go tool nsgo test -run '^$' ./... -- -exec true` builds every test binary without running one. It rebuilds on every run, saves, then deletes every older cache on `main` under its runner's prefix.
- **Four caches**, under `go-<os>-<arch>-<go version>-<job>-<hash of every go.sum>-<UTC time of the run>`:
  - `scope` (Classify change scope: the modules `go list` downloads for every example, and ciscope), `windows` (Test (Windows)) and `macos` (Test (macOS)) on GitHub's runners.
  - `cirun`, shared by Test (Linux) and Check and examples (Linux), built by a `cache.yml` job that runs on a Cirun VM. `.github/actions/setup-go` prefixes a self-hosted runner's keys `go-self-hosted-`, from `runner.environment`, so a hosted cache and a VM cache never restore in each other's place.
- **`ci.yml` never saves a cache.** Test (Linux) and Check and examples (Linux) restore the `cirun` cache only on a Cirun VM (`restore: ${{ runner.environment == 'self-hosted' }}`); their hosted runs (fork pull requests, manual runs, the nightly run) restore none, as a hosted Linux cache would add about 2 GB.
- **No other workflow saves a Go cache.** CodeQL and the admin browser smoke test, which run on a Cirun VM on pushes to `main`, use the setup-go action with `job: cirun` and the same self-hosted condition; Nightly's `macos` and `mobile-smoke-ios` jobs restore the `macos` cache. Every other `actions/setup-go` step (agent eval, govulncheck, release, the rest of Nightly) sets `cache: false`. `cache.yml`'s `scope` job deletes any `setup-go-` cache left on `main`.

## Sizes

Built from empty in the first `cache.yml` run (2026-12-14, on the pull request that added it):

| Cache | Build time | Size |
|---|---|---|
| `cirun` (Cirun VM) | 8 min | 1.59 GB |
| `windows` | 19 min | 1.52 GB |
| `macos` | 15 min | 1.46 GB |
| `scope` | 1 min | 0.61 GB |

About 5.2 GB in total, against 9.3 GB for the three Go caches `ci.yml` had saved on `main`, and the 2.2 GB of `setup-go-` caches go away.

That pull request's own CI run restored none of them: `main`'s old caches still held the repository above 10 GB, and GitHub evicted the four new caches, which nothing had read yet, before Test (Linux) and Check and examples (Linux) started. The first `cache.yml` run on `main` deletes the old caches; warm timings are measured after it.

## Alternatives considered

- **Keep saving from `ci.yml`, with a smaller cache**: needs no extra workflow and keeps the cache exactly what the job built. Rejected because a job's cache then grows by every package `main` builds over five days, and a hosted run's cache cannot serve the Cirun VMs, whose paths differ.
- **One cache per job on Cirun, Test (Linux)'s and Check and examples (Linux)'s apart**: each restores only what it builds. Rejected because they compile mostly the same packages, and a second 1.5 GB cache would bring the total back near the limit.
- **Build the caches with the full test run instead of `-exec true`**: also warms test results. Rejected because test results are not what the jobs miss, and running the suites would take each `cache.yml` job as long as the CI job it serves.
- **Delete `main`'s old caches by hand to measure warm timings on the pull request**: gives numbers before merging. Rejected because it would leave every other pull request's runs that day cold, and the merge-time cleanup deletes the same caches.

## Consequences

- The four caches stay near their built size, about 5.2 GB together, so they no longer evict each other, and pull requests restore a cache built that day from `main`.
- Test (Linux) and Check and examples (Linux) get a cache on Cirun, built at the paths the VMs use.
- Costs: a daily scheduled run on three hosted runners and one Cirun VM (about 45 runner minutes); a cache is at most a day behind `main`, and a pull request that changes go.sum falls back to the job's newest cache under the old hash. Hosted Linux runs of the two Linux jobs and the hosted Linux jobs of Nightly, agent eval, govulncheck and release build cold.

## Revision (2026-12-18): Nightly runs after a fresh cache

The daily run first ran at 05:17 Asia/Tokyo, after Nightly, and skipped its rebuild when that UTC day's key already existed. GitHub delays scheduled runs by hours (the runs meant for 20:17 UTC started at 01:26, 09:13, 14:59 and 23:39), so one run often landed on the next UTC day and the following one skipped: on 12-17 Nightly started at 21:58 UTC on a cache built at 01:26 from a main 20 hours older, and its macOS suite recompiled the editor, launcher and game commands until it ran out of its 75 minutes. The key now ends in the run's UTC time, every run rebuilds, and the scheduled run's last job starts Nightly with `gh workflow run`, so Nightly always restores caches built from main minutes before, whatever GitHub's delay. Nightly's start time follows the cache run's instead of a fixed hour, and a push to `main` that changes a `go.sum` and the daily run on the same day both rebuild where one used to skip.

## Revision (2027-01-01): Blacksmith instead of Cirun

The Linux and macOS jobs moved to Blacksmith ([Linux and macOS on Blacksmith](2027-01-01-linux-and-macos-on-blacksmith.md)). The `cirun` cache is now `linux`, restored by every run of Test (Linux), Check and examples (Linux), CodeQL's Go analysis and the admin browser smoke test, without the self-hosted condition. `scope`, `linux` and `macos` live in Blacksmith's cache, outside GitHub's 10 GB, so only the Windows job deletes older caches.

## Revision (2027-01-01): the builds the tests themselves run

The caches held every test binary's packages, which leaves out what the tests build with the go command: the commands, compiled and linked as main packages (only the macOS job built those), and the web builds, for which the standard library, NSGo and the game module compile again for js/wasm. On Linux `GOCACHEPROG` keeps them from one run to the next. On Windows every run compiled them inside the tests, several tests compiling the same packages at once, and the tests' own limits ran out: in two runs `TestPhoneWebBuildPlayModeBridgeHeadlessBrowserIntegration`'s web build took 4 minutes 55 seconds and 5 minutes 7 of its 5 minutes, `TestBuildAndHelp` up to 15 minutes, and `internal/gamecli` passed its 60-minute `-timeout` in the web build of `TestPluginAcceptanceEndToEndAllContributionsAndTargets`. With the packages cached, Linux runs the two web tests in 21 and 13 seconds.

The `build-what-tests-build` action runs those builds one after another: the three commands, the web release of the phone test's own app (a release's build tags follow what the app uses and are part of every package's key, so another app's build would not do) and the web check and build of the starter template. `cache.yml`'s Windows and macOS jobs run it before saving, so the caches hold the packages; Test (Windows) on main and Nightly's macOS suite run it before their tests, so what changed since the cache was built compiles before the tests' clocks start. On a 24-core Linux machine with an empty build cache the action took 3 minutes 55 seconds, and after it the whole plugin test took 34 seconds, 5 of them in the web check. Giving the tests more time was rejected, since they would spend it compiling the same packages again every run.
