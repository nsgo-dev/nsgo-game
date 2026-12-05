# Agent Note: Examples workflow runs its macOS work in one job

Status: implemented

## Problem

The Examples workflow ran its macOS work, besides the mobile smoke run, in four `macos-15` jobs: two `apple` matrix entries (Cave Run and the tutorial, each `go tool nsgo test ./...` and `go tool nsgo check -target ios,ios_simulator`), `examples-ios` (the iOS check for every other selected example) and `caverun-steam-depots` (`game release -channel steam` and seven assertions on its output, on main and manual runs only). A pull request that selects every example therefore asked for three macOS runners, a push to main for four. Each job runs for about a minute or two (1.3, 0.9, 1.7 and 2.4 minutes on recent runs), but each waits for a macOS runner first, and that wait dominates: across this repository's workflows a pull request commit requests nine or ten macOS runners, the median wait per macOS job is 27 to 32 minutes, and on busy days the Examples macOS jobs of one run waited between 34 and 172 minutes. The workflow finishes only when the slowest of its draws from that queue does, and every extra job lengthens the queue every other workflow's macOS job waits in.

## Decision

- `apple` ("Test and check the examples (macOS, iOS)") is the workflow's only macOS job apart from `mobile-smoke-ios`. It runs on `macos-15` with a 40-minute timeout when any example is selected (`needs.scope.outputs.examples != '[]'`), which is the union of the selections that gated the three jobs it replaces.
- It checks out once and sets up Go once from the root `go.mod`, with setup-go's cache keyed on `examples/*/go.sum` and `go.sum`, the key `examples-ios` used. `examples/caverun/go.mod` and `examples/tutorial/go.mod` declare the same Go version as the root module.
- Its work steps keep the commands, working directories and assertions of the jobs they come from, and each keeps that job's selection condition from [the affected-examples selection](2026-12-04-examples-affected-selection.md): Cave Run's macOS test and iOS check run when Cave Run is selected, the Steam depot build when Cave Run is selected on a push or manual run (it stays off pull requests, as the separate job was), the tutorial's two steps when the tutorial is selected, and the loop over the other examples when the selection holds an example other than those two.
- Every work step also carries `!cancelled()`, so a failing step does not skip the ones after it on the same commit; the job, and through it `Examples Required CI`, still fails when any step fails.
- `Examples Required CI` no longer lists `examples-ios` and `caverun-steam-depots`. `mobile-smoke-ios` stays a separate job: it runs only when `mobile_smoke` is set and takes six minutes of simulator time on its own.

This replaces the separate `examples-ios` job described in [the examples iOS targets note](2026-11-27-examples-ios-targets.md); that note's platform declarations and repocheck guard are unchanged.

The workflow layout above is superseded in part by [CI one job per system](2026-12-06-ci-one-job-per-system.md): pull requests and pushes run `.github/workflows/ci.yml`, one job per system, and the heavy checks run in `.github/workflows/nightly.yml`; what this note decides about running the examples' macOS work in one job still holds there.

## Alternatives considered

- **Keep the jobs separate and rely on parallelism**: the jobs do run in parallel once they have runners, which is the strongest argument for keeping them, and a failure is reported under its own check name. But the runners are the scarce part: four parallel jobs wait for four runners, and the run ends after the slowest wait, so parallelism makes the workflow slower here, not faster. Step names in the merged job's log still say which check failed.
- **Fold the iOS checks into `mobile-smoke-ios` as well**: it would save one more macOS draw when mobile smoke runs, but that job is conditional and simulator-bound, and coupling the required checks to it would make every example check wait for a simulator boot.
- **Run the Steam depot build on Linux**: it would leave the macOS queue entirely, but the build produces a `macos_universal` app bundle, which the existing job deliberately builds on macOS; moving it changes what is tested.

## Consequences

- A pull request run of the Examples workflow requests one macOS runner instead of three (two instead of four with mobile smoke), and a push to main one instead of four; two fewer macOS requests per pull request commit shorten the queue every other workflow's macOS jobs wait in. The duplicated checkout, Go setup and runner boot of the extra jobs, about two runner-minutes per pull request run and three per push, go away.
- The merged job runs its steps in sequence, about four minutes on a pull request and six to seven with the Steam build on main, against the roughly half-hour median wait it replaces several times over.
- A failure now shows as the `apple` check failing with a failed step inside it instead of a separately named check; reviewers read the step name to see which example or check broke.
- A new example-specific macOS check belongs in this job as a step gated by its selection condition, not in a new macOS job.
