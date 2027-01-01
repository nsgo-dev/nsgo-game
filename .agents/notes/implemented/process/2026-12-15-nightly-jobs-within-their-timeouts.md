# Agent Note: Nightly's race shards and macOS suite finish inside their timeouts

Status: implemented

## Problem

Three Nightly jobs failed every night of the week before 2026-12-15 (runs 47713865710 to 49519270147):

- `Race detector (Linux, packages 1/3)` and `(packages 3/3)` were cancelled at their 35-minute `timeout-minutes` on most nights, and `packages 2/3` took about 24 minutes. The non-editor packages were dealt round-robin by `go list` order, so the slow ones bunched up: on 2026-12-15 shard 1 held `internal/gamecli` (1,390 test-seconds) and `pkg/scenemodel`, and shard 3 held `internal/repocheck`, `pkg/cutscene`, `pkg/render3d/lightbake` and five `pkg/pixelfx` effect packages. `pkg/scenemodel` had never finished under `-race` in any of those runs: 352 to 470 of its 752 tests ran before the cancellation, about 1,800 test-seconds, so the whole package would need about 50 minutes, past go test's 25-minute `-timeout` on its own.
- In `internal/repocheck`, `TestNoPrivateFindings` took 12 to 14 minutes under `-race` (80 seconds without it on the macOS runner) and on 2026-12-15 passed the package's 25-minute `-timeout`. It runs ten regular expressions over every tracked file; nine of them start with `\b` or an alternation, which leaves Go's regexp no literal prefix to skip ahead to, so each steps its matcher through every byte of all 13,500 files.
- Shard 1 also failed `TestKilnBuiltInExamplesAssetsAndLoading` (`pkg/launcher`) with a data race. The test's subscriber incremented a plain `int`; `OpenKilnExampleAsync` notifies subscribers from its loading goroutine, as the launcher does for every asynchronous load, and the production subscriber (`ui_shell.go`) hops to the engine goroutine with `cx.Post`. The race was the test's, not the launcher's.
- `macOS suite, IPA size budget and Steam depots` was cancelled at 75 minutes every night while still in its first work step, so the IPA budget and the Steam depots never ran. One 3-core runner compiled the root and tools modules' test binaries from a build cache that held only the iOS vet's packages, ran both suites side by side, and served the tests that themselves run `go build`: `apps/editor`'s and `apps/launcher`'s builds took 23 minutes each, and `internal/gamecli` passed its 25-minute `-timeout` (`TestGeneratedProjectCIWorkflowRuns` was the test running when it fired).

## Decision

- **Four package shards, dealt by measured time.** `race-linux`'s step deals every package but those split by test name into four shards by `PACKAGE_SECONDS`, the test-seconds the slowest packages spend under `-race` (an unlisted package counts as 5): slowest first, each to the shard with the least so far, with ties to the lower shard. Every shard computes the same deal from the same `go list` output. On the 2026-12-15 run's numbers each shard got about 2,600 test-seconds; the 2,470 of `packages 2/3` took 24 minutes.
- **`pkg/scenemodel` is split by test name**, as `pkg/editor` already was: `A-M`, `N-R`, and a last shard that skips those ranges, so a test whose name fits neither still runs, and so do the package's examples.
- **`pkg/render3d/lightbake` is split too, and the deal uses Blacksmith's times** (2027-01-01). Its tests had grown from 630 to about 1,670 test-seconds under `-race` even on Blacksmith's 4-vCPU runner, past the 25-minute `-timeout` whatever shard it was in, so `lightbake R` runs the ray query tests (840 seconds, 320 of them `TestRayQueryCameraMaterials`) and `lightbake rest` skips them. `PACKAGE_SECONDS` now holds that runner's times, and each of the four package shards gets about 1,280 test-seconds.
- **The privacy scan skips a rule when the file cannot match it.** Each secret rule lists literals every match contains (`AKIA`/`ASIA`, `ghp_`…, `T3BlbkFJ`, `PRIVATE KEY-----`, …), the personal path rule `Users` and `/home/`, and the case-insensitive secret assignment rule its keywords, looked for in the case-folded text. The findings are the same: every exemption still matches, and `TestSecretRulesFindEveryShape` gives each rule a match, including the long s and Kelvin sign that case folding maps to `s` and `k`. On the Mac Studio `TestNoPrivateFindings` went from 31 seconds to 5, and from 8 minutes 25 to 1 minute 37 under `-race`.
- **The macOS work is two jobs.** `macOS suite` tests the root module; `macOS tools module, IPA size budget and Steam depots` does the rest. `cache.yml`'s macOS job, whose cache both restore, also builds the root and tools modules' macOS test binaries (`-run '^$' -- -exec true`, as its Windows job does), so the suite compiles only what changed since the cache was built.

## Alternatives considered

- **More round-robin shards**: four round-robin shards still put 3,100 of the 8,300 package test-seconds in one shard on 2026-12-15's order, because adjacent packages in `go list` order (the `pkg/pixelfx` effects, `pkg/render3d` and its `lightbake`) are slow together.
- **A weights file kept by a tool, or timing read from the previous night's run**: exact, but a job that reads another run's logs fails differently from one that tests, and the list changes rarely; the step's comment says when a package belongs in it.
- **Skipping `TestNoPrivateFindings` under `-race`**: it would hide the scan's cost rather than remove it, and the scan also runs on every pull request in `Test (Linux)`.
- **Raising `timeout-minutes` on the macOS job**: most of its time was compiling from a cold cache, which a longer timeout pays for again every night; and the work after the suite never ran.
- **Splitting the macOS root suite across several Macs**: the organization has five concurrent macOS jobs, which Nightly already shares with `Test (macOS)` and the iOS simulator smoke run.

## Consequences

- Nightly runs 15 race jobs instead of 9 and two macOS jobs instead of one, all on Blacksmith since [2027-01-01](2027-01-01-linux-and-macos-on-blacksmith.md), where the macOS suite takes 20 minutes; on GitHub's 3-core Mac it took 65 and four of its packages passed the 25-minute `-timeout`.
- The macOS cache grows by the macOS test binaries' packages (the Windows cache, which holds the same set for Windows, is 1.5 GB), and `Test (macOS)` restores the larger cache on every pull request. The repository's caches were 5.4 GB of GitHub's 10 GB before.
- `cache.yml`'s macOS job compiles every macOS test binary once a day, inside its 90-minute timeout; until it has run on `main`, the macOS suite still compiles from the iOS vet's cache.
- `PACKAGE_SECONDS` is hand-kept: a package whose race tests grow past about 40 seconds without being listed counts as 5 and can unbalance its shard, which shows as one race shard running much longer than the others.
